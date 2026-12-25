use std::io::Cursor;
use std::sync::{Arc, Mutex};

use anyhow::{Context, Result, bail};
use base64::Engine;
use image::{DynamicImage, ImageFormat, Luma};
use qrcode::QrCode;
use serde::Serialize;
use tokio::sync::broadcast;
use tracing::{info, warn};
use whatsapp_rust::prelude::*;
use whatsapp_rust::wacore::types::events::PairingQrCode;

use crate::api::PickerSessions;
use crate::core::Handler;
use crate::database::Database;
use crate::msgcache::MsgCache;

#[derive(Debug, Clone, Serialize)]
pub struct BotState {
    pub phase: String, // stopped | starting | pairing | online
    pub running: bool,
    #[serde(rename = "loggedIn")]
    pub logged_in: bool,
    pub jid: String,
    #[serde(rename = "pushName")]
    pub push_name: String,
    pub qr: String,
}

impl Default for BotState {
    fn default() -> Self {
        Self {
            phase: "stopped".to_string(),
            running: false,
            logged_in: false,
            jid: String::new(),
            push_name: String::new(),
            qr: String::new(),
        }
    }
}

struct Inner {
    phase: String,
    qr: String,
    jid: String,
    push_name: String,
    client: Option<Arc<Client>>,
    handle: Option<BotHandle>,
}

pub struct BotManager {
    session_path: String,
    db: Database,
    cache: Arc<MsgCache>,
    sessions: Arc<PickerSessions>,
    handler: Arc<Handler>,
    inner: Mutex<Inner>,
    state_tx: broadcast::Sender<BotState>,
}

impl BotManager {
    pub fn new(
        session_path: String,
        db: Database,
        cache: Arc<MsgCache>,
        sessions: Arc<PickerSessions>,
        handler: Arc<Handler>,
    ) -> Arc<Self> {
        let (state_tx, _) = broadcast::channel(32);
        Arc::new(Self {
            session_path,
            db,
            cache,
            sessions,
            handler,
            inner: Mutex::new(Inner {
                phase: "stopped".to_string(),
                qr: String::new(),
                jid: String::new(),
                push_name: String::new(),
                client: None,
                handle: None,
            }),
            state_tx,
        })
    }

    pub fn subscribe(&self) -> broadcast::Receiver<BotState> {
        self.state_tx.subscribe()
    }

    pub fn client(&self) -> Option<Arc<Client>> {
        self.inner.lock().unwrap().client.clone()
    }

    pub fn state(&self) -> BotState {
        let mut guard = self.inner.lock().unwrap();
        let mut s = BotState {
            phase: guard.phase.clone(),
            running: false,
            logged_in: false,
            jid: guard.jid.clone(),
            push_name: guard.push_name.clone(),
            qr: guard.qr.clone(),
        };
        if let Some(c) = guard.client.as_ref() {
            s.logged_in = c.is_logged_in();
            s.running = guard.handle.is_some();
            if s.logged_in {
                s.phase = "online".to_string();
                guard.phase = "online".to_string();
            }
        }
        s
    }

    pub fn emit(&self) {
        let snapshot = self.state();
        let _ = self.state_tx.send(snapshot);
    }

    pub async fn start(self: &Arc<Self>) -> Result<()> {
        {
            let mut guard = self.inner.lock().unwrap();
            if matches!(guard.phase.as_str(), "online" | "pairing" | "starting") {
                return Ok(());
            }
            guard.phase = "starting".to_string();
            guard.qr.clear();
        }
        self.emit();

        if let Some(parent) = std::path::Path::new(&self.session_path).parent() {
            if !parent.as_os_str().is_empty() {
                let _ = std::fs::create_dir_all(parent);
            }
        }

        let backend = match SqliteStore::open(&self.session_path).await {
            Ok(b) => b,
            Err(e) => {
                self.reset_stopped(false);
                return Err(anyhow::anyhow!("open session store: {e}"));
            }
        };

        let mgr = self.clone();
        let handler = self.handler.clone();
        let db = self.db.clone();
        let cache = self.cache.clone();
        let sessions = self.sessions.clone();

        let bot = Bot::builder()
            .with_backend(backend)
            .on_event(move |event, client| {
                let mgr = mgr.clone();
                let handler = handler.clone();
                let db = db.clone();
                let cache = cache.clone();
                let sessions = sessions.clone();
                async move {
                    mgr.watch_event(&event, &client);
                    handler
                        .handle_event(&event, client, db, cache, sessions)
                        .await;
                }
            })
            .build()
            .await
            .context("build whatsapp-rust bot")?;

        let handle = bot.spawn();
        let client = handle.client();
        {
            let mut guard = self.inner.lock().unwrap();
            guard.client = Some(client);
            guard.handle = Some(handle);
        }

        self.db.save_running(true);
        self.emit();
        Ok(())
    }

    pub async fn resume(self: &Arc<Self>, running: bool) -> Result<()> {
        if !running {
            return Ok(());
        }
        self.start().await
    }

    pub async fn stop(self: &Arc<Self>) {
        self.stop_inner(true).await;
    }

    pub async fn shutdown(self: &Arc<Self>) {
        self.stop_inner(false).await;
    }

    async fn stop_inner(&self, clear_intent: bool) {
        let handle = {
            let mut guard = self.inner.lock().unwrap();
            guard.phase = "stopped".to_string();
            guard.qr.clear();
            guard.client = None;
            guard.handle.take()
        };
        if let Some(h) = handle {
            let _ = h.shutdown().await;
        }
        if clear_intent {
            self.db.save_running(false);
        }
        self.emit();
    }

    pub async fn logout(self: &Arc<Self>) -> Result<()> {
        let (client, handle) = {
            let mut guard = self.inner.lock().unwrap();
            let c = guard.client.clone();
            if c.as_ref().is_none_or(|c| !c.is_logged_in()) {
                bail!("bot is not logged in to WhatsApp");
            }
            guard.phase = "stopped".to_string();
            guard.qr.clear();
            guard.jid.clear();
            guard.push_name.clear();
            guard.client = None;
            (c.unwrap(), guard.handle.take())
        };

        let _ = client.logout().await;
        if let Some(h) = handle {
            let _ = h.shutdown().await;
        }
        self.db.save_running(false);
        self.emit();
        Ok(())
    }

    pub fn set_local_push_name(&self, name: &str) {
        self.inner.lock().unwrap().push_name = name.to_string();
        self.emit();
    }

    fn reset_stopped(&self, clear_intent: bool) {
        let mut guard = self.inner.lock().unwrap();
        guard.phase = "stopped".to_string();
        guard.qr.clear();
        guard.client = None;
        guard.handle = None;
        drop(guard);
        if clear_intent {
            self.db.save_running(false);
        }
        self.emit();
    }

    fn watch_event(&self, event: &Event, _client: &Arc<Client>) {
        match event {
            Event::PairingQrCode(PairingQrCode { code, .. }) => {
                let png = encode_qr(code);
                {
                    let mut guard = self.inner.lock().unwrap();
                    guard.phase = "pairing".to_string();
                    guard.qr = png;
                }
                info!("bot: QR code ready for pairing");
                self.emit();
            }
            Event::PairSuccess(info) => {
                {
                    let mut guard = self.inner.lock().unwrap();
                    guard.qr.clear();
                    guard.jid = info.id.to_non_ad().to_string();
                }
                self.emit();
            }
            Event::Connected(_) => {
                {
                    let mut guard = self.inner.lock().unwrap();
                    guard.phase = "online".to_string();
                    guard.qr.clear();
                }
                info!("bot: connected to WhatsApp");
                self.emit();
            }
            Event::SelfPushNameUpdated(upd) => {
                self.inner.lock().unwrap().push_name = upd.new_name.clone();
                self.emit();
            }
            Event::LoggedOut(_) => {
                warn!("bot: logged out from WhatsApp");
                self.reset_stopped(true);
            }
            Event::Disconnected(_) | Event::StreamReplaced(_) => {
                self.emit();
            }
            _ => {}
        }
    }
}

pub fn encode_qr(code: &str) -> String {
    let Ok(qr) = QrCode::new(code.as_bytes()) else {
        return String::new();
    };
    let img = qr
        .render::<Luma<u8>>()
        .min_dimensions(256, 256)
        .quiet_zone(true)
        .build();
    let mut out = Cursor::new(Vec::new());
    if DynamicImage::ImageLuma8(img)
        .write_to(&mut out, ImageFormat::Png)
        .is_err()
    {
        return String::new();
    }
    format!(
        "data:image/png;base64,{}",
        base64::engine::general_purpose::STANDARD.encode(out.into_inner())
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_encode_qr_produces_png_data_url() {
        let url = encode_qr("neo-rust-qr-test");
        assert!(url.starts_with("data:image/png;base64,"));
        assert!(url.len() > 100);
    }
}
