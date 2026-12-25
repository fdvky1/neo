use std::convert::Infallible;
use std::sync::Arc;
use std::time::Duration;

use axum::extract::{Multipart, State};
use axum::http::{HeaderMap, StatusCode};
use axum::response::sse::{Event as SseEvent, KeepAlive, Sse};
use axum::response::{Html, IntoResponse, Redirect, Response};
use axum::routing::{get, post};
use axum::{Json, Router};
use base64::Engine;
use futures_util::stream::Stream;
use serde::{Deserialize, Serialize};
use tokio::sync::{broadcast as tokio_broadcast, watch};
use tokio_stream::StreamExt;
use tokio_stream::wrappers::BroadcastStream;
use tracing::{error, info};
use whatsapp_rust::TextStatusExpiry;

use crate::bot::{BotManager, BotState};
use crate::broadcast::{self, BroadcastOptions, BroadcastResult};
use crate::database::{BroadcastSettings, Database};
use crate::helper::media_convert;

#[derive(Clone)]
pub struct WebState {
    pub bot: Arc<BotManager>,
    pub db: Database,
    pub broadcast_tx: tokio_broadcast::Sender<BroadcastResult>,
    pub cancel_broadcast: Arc<watch::Sender<bool>>,
}

pub fn spawn_dashboard(
    addr: String,
    bot: Arc<BotManager>,
    db: Database,
    cancel_broadcast: Arc<watch::Sender<bool>>,
) {
    if addr.trim().is_empty() {
        return;
    }
    let (broadcast_tx, _) = tokio_broadcast::channel(32);
    let state = WebState {
        bot,
        db,
        broadcast_tx,
        cancel_broadcast,
    };

    let app = Router::new()
        .route("/", get(|| async { Redirect::temporary("/_/") }))
        .route("/_", get(|| async { Redirect::temporary("/_/") }))
        .route("/_/", get(dashboard_page))
        .route("/api/bot/state", get(get_state))
        .route("/api/bot/events", get(sse_events))
        .route("/api/bot/start", post(start_bot))
        .route("/api/bot/stop", post(stop_bot))
        .route("/api/bot/logout", post(logout_bot))
        .route("/api/bot/name", post(set_name))
        .route("/api/bot/about", post(set_about))
        .route("/api/bot/photo", post(set_photo))
        .route("/api/bot/broadcast", get(broadcast_preview).post(send_broadcast))
        .route("/api/collections/wa_users", get(list_users))
        .route("/api/collections/wa_groups", get(list_groups))
        .route("/api/collections/filters", get(list_filters))
        .with_state(state);

    tokio::spawn(async move {
        let listener = match tokio::net::TcpListener::bind(&addr).await {
            Ok(l) => l,
            Err(e) => {
                error!("dashboard: failed to bind {}: {}", addr, e);
                return;
            }
        };
        info!("Dashboard listening on http://{}/_/", addr);
        if let Err(e) = axum::serve(listener, app).await {
            error!("dashboard: server stopped: {}", e);
        }
    });
}

fn require_auth(headers: &HeaderMap, db: &Database) -> Result<(), Response> {
    let Some(auth) = headers
        .get(axum::http::header::AUTHORIZATION)
        .and_then(|v| v.to_str().ok())
    else {
        return Err((
            StatusCode::UNAUTHORIZED,
            [(
                axum::http::header::WWW_AUTHENTICATE,
                "Basic realm=\"neo-dashboard\"",
            )],
            Json(serde_json::json!({"error": "authentication required"})),
        )
            .into_response());
    };

    if let Some(b64) = auth.strip_prefix("Basic ") {
        if let Ok(raw) = base64::engine::general_purpose::STANDARD.decode(b64.trim()) {
            if let Ok(pair) = String::from_utf8(raw) {
                if let Some((email, pass)) = pair.split_once(':') {
                    if db.verify_admin(email, pass) {
                        return Ok(());
                    }
                }
            }
        }
    }

    Err((
        StatusCode::UNAUTHORIZED,
        [(
            axum::http::header::WWW_AUTHENTICATE,
            "Basic realm=\"neo-dashboard\"",
        )],
        Json(serde_json::json!({"error": "invalid credentials"})),
    )
        .into_response())
}

fn bad_request(msg: impl Into<String>) -> Response {
    (
        StatusCode::BAD_REQUEST,
        Json(serde_json::json!({"error": msg.into()})),
    )
        .into_response()
}

async fn dashboard_page(State(st): State<WebState>, headers: HeaderMap) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    Html(DASHBOARD_HTML).into_response()
}

async fn get_state(State(st): State<WebState>, headers: HeaderMap) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    Json(st.bot.state()).into_response()
}

async fn sse_events(
    State(st): State<WebState>,
    headers: HeaderMap,
) -> Result<Sse<impl Stream<Item = Result<SseEvent, Infallible>>>, Response> {
    require_auth(&headers, &st.db)?;

    let initial: BotState = st.bot.state();
    let state_rx = BroadcastStream::new(st.bot.subscribe()).filter_map(|msg| match msg {
        Ok(s) => serde_json::to_string(&s)
            .ok()
            .map(|data| Ok(SseEvent::default().event("bot/state").data(data))),
        Err(_) => None,
    });
    let bc_rx = BroadcastStream::new(st.broadcast_tx.subscribe()).filter_map(|msg| match msg {
        Ok(b) => serde_json::to_string(&b)
            .ok()
            .map(|data| Ok(SseEvent::default().event("bot/broadcast").data(data))),
        Err(_) => None,
    });

    let init_stream = futures_util::stream::once(async move {
        let data = serde_json::to_string(&initial).unwrap_or_default();
        Ok(SseEvent::default().event("bot/state").data(data))
    });

    let merged = init_stream.chain(state_rx.merge(bc_rx));
    Ok(Sse::new(merged).keep_alive(KeepAlive::new().interval(Duration::from_secs(15))))
}

async fn start_bot(State(st): State<WebState>, headers: HeaderMap) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    if let Err(e) = st.bot.start().await {
        return bad_request(format!("start: {e}"));
    }
    Json(st.bot.state()).into_response()
}

async fn stop_bot(State(st): State<WebState>, headers: HeaderMap) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    st.bot.stop().await;
    Json(st.bot.state()).into_response()
}

async fn logout_bot(State(st): State<WebState>, headers: HeaderMap) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    if let Err(e) = st.bot.logout().await {
        return bad_request(format!("logout: {e}"));
    }
    Json(st.bot.state()).into_response()
}

#[derive(Deserialize)]
struct NameBody {
    name: String,
}

async fn set_name(
    State(st): State<WebState>,
    headers: HeaderMap,
    Json(body): Json<NameBody>,
) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    let Some(client) = st.bot.client().filter(|c| c.is_logged_in()) else {
        return bad_request("bot is not logged in to WhatsApp");
    };
    let name = body.name.trim();
    if name.is_empty() {
        return bad_request("name is required");
    }
    if let Err(e) = client.profile().set_push_name(name).await {
        return bad_request(format!("set name: {e}"));
    }
    st.bot.set_local_push_name(name);
    Json(st.bot.state()).into_response()
}

#[derive(Deserialize)]
struct AboutBody {
    text: String,
}

async fn set_about(
    State(st): State<WebState>,
    headers: HeaderMap,
    Json(body): Json<AboutBody>,
) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    let Some(client) = st.bot.client().filter(|c| c.is_logged_in()) else {
        return bad_request("bot is not logged in to WhatsApp");
    };
    let text = body.text.trim();
    let res = if text.is_empty() {
        client.profile().clear_text_status().await
    } else {
        client
            .profile()
            .set_text_status(text, None, TextStatusExpiry::Never)
            .await
    };
    if let Err(e) = res {
        return bad_request(format!("set status: {e}"));
    }
    Json(st.bot.state()).into_response()
}

async fn set_photo(
    State(st): State<WebState>,
    headers: HeaderMap,
    mut multipart: Multipart,
) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    let Some(client) = st.bot.client().filter(|c| c.is_logged_in()) else {
        return bad_request("bot is not logged in to WhatsApp");
    };
    let mut raw = None;
    while let Ok(Some(field)) = multipart.next_field().await {
        if field.name() == Some("photo") {
            if let Ok(bytes) = field.bytes().await {
                raw = Some(bytes.to_vec());
                break;
            }
        }
    }
    let Some(raw) = raw else {
        return bad_request("photo file is required");
    };
    let jpeg = match tokio::task::spawn_blocking(move || media_convert::convert_to_profile_jpeg(&raw)).await {
        Ok(Ok(j)) => j,
        Ok(Err(e)) => return bad_request(e.to_string()),
        Err(e) => return bad_request(e.to_string()),
    };
    if let Err(e) = client.profile().set_profile_picture(jpeg).await {
        return bad_request(format!("set photo: {e}"));
    }
    Json(st.bot.state()).into_response()
}

#[derive(Serialize)]
struct BroadcastPreviewResponse {
    text: String,
    #[serde(rename = "groupOnly")]
    group_only: bool,
    groups: usize,
    users: usize,
}

async fn broadcast_preview(State(st): State<WebState>, headers: HeaderMap) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    let saved = st.db.load_broadcast();
    let (groups, users) = broadcast::counts(&st.db);
    Json(BroadcastPreviewResponse {
        text: saved.text,
        group_only: saved.group_only,
        groups,
        users,
    })
    .into_response()
}

#[derive(Deserialize)]
struct BroadcastBody {
    text: String,
    #[serde(rename = "groupOnly", default)]
    group_only: bool,
}

async fn send_broadcast(
    State(st): State<WebState>,
    headers: HeaderMap,
    Json(body): Json<BroadcastBody>,
) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    let Some(client) = st.bot.client().filter(|c| c.is_logged_in()) else {
        return bad_request("bot is not logged in to WhatsApp");
    };
    let text = body.text.trim().to_string();
    if text.is_empty() {
        return bad_request("message is required");
    }
    let Some(guard) = broadcast::try_lock() else {
        return bad_request("another broadcast is running");
    };

    st.db.save_broadcast(&BroadcastSettings {
        text: text.clone(),
        group_only: body.group_only,
    });

    let db = st.db.clone();
    let tx = st.broadcast_tx.clone();
    let cancel_rx = st.cancel_broadcast.subscribe();
    tokio::spawn(async move {
        let _guard = guard;
        let tx_clone = tx.clone();
        let res = broadcast::send_broadcast(
            &db,
            client,
            text,
            BroadcastOptions {
                group_only: body.group_only,
            },
            cancel_rx,
            move |snap| {
                let _ = tx_clone.send(snap);
            },
        )
        .await;
        let _ = tx.send(res);
    });

    (StatusCode::ACCEPTED, Json(serde_json::json!({"started": true}))).into_response()
}

async fn list_users(State(st): State<WebState>, headers: HeaderMap) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    Json(st.db.list_users()).into_response()
}

async fn list_groups(State(st): State<WebState>, headers: HeaderMap) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    Json(st.db.list_groups()).into_response()
}

async fn list_filters(State(st): State<WebState>, headers: HeaderMap) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    Json(st.db.list_filters()).into_response()
}

const DASHBOARD_HTML: &str = r#"<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>neo — Bot Dashboard</title>
<style>
  :root { color-scheme: light dark; font-family: system-ui, -apple-system, sans-serif; }
  body { max-width: 860px; margin: 2rem auto; padding: 0 1rem; line-height: 1.5; }
  h1, h2 { margin-top: 1.5rem; }
  .card { border: 1px solid #8884; border-radius: 8px; padding: 1rem 1.25rem; margin: 1rem 0; }
  .row { display: flex; gap: .6rem; flex-wrap: wrap; align-items: center; }
  button { padding: .45rem .9rem; cursor: pointer; border-radius: 6px; border: 1px solid #8886; }
  input, textarea { width: 100%; box-sizing: border-box; padding: .5rem; margin: .35rem 0 .65rem; border-radius: 6px; border: 1px solid #8886; }
  .badge { display: inline-block; padding: .15rem .55rem; border-radius: 999px; font-size: .85rem; border: 1px solid #8886; }
  #qr img { max-width: 260px; border-radius: 8px; margin-top: .75rem; background: #fff; padding: 8px; }
  pre { overflow-x: auto; font-size: .85rem; }
</style>
</head>
<body>
  <h1>neo (Rust) — Admin Dashboard</h1>

  <div class="card">
    <div class="row">
      <strong>Status:</strong> <span id="phase" class="badge">loading...</span>
      <span id="identity"></span>
    </div>
    <div class="row" style="margin-top:.8rem">
      <button onclick="post('/api/bot/start')">Start</button>
      <button onclick="post('/api/bot/stop')">Stop</button>
      <button onclick="post('/api/bot/logout')">Logout</button>
    </div>
    <div id="qr"></div>
  </div>

  <div class="card">
    <h2>Profile</h2>
    <label>Push Name</label>
    <div class="row">
      <input id="nameInput" placeholder="Bot name" style="flex:1;margin:0" />
      <button onclick="setName()">Save Name</button>
    </div>
    <label style="display:block;margin-top:.8rem">About / Status</label>
    <div class="row">
      <input id="aboutInput" placeholder="Status text" style="flex:1;margin:0" />
      <button onclick="setAbout()">Save About</button>
    </div>
    <label style="display:block;margin-top:.8rem">Profile Photo</label>
    <div class="row">
      <input id="photoInput" type="file" accept="image/*" style="flex:1;margin:0" />
      <button onclick="setPhoto()">Upload Photo</button>
    </div>
  </div>

  <div class="card">
    <h2>Broadcast</h2>
    <div id="bcCounts">Loading targets...</div>
    <textarea id="bcText" rows="3" placeholder="Broadcast message..."></textarea>
    <div class="row">
      <label><input id="bcGroupOnly" type="checkbox" style="width:auto;margin:0 .4rem 0 0" />Groups only</label>
      <button onclick="sendBroadcast()">Send Broadcast</button>
    </div>
    <pre id="bcProgress"></pre>
  </div>

  <script>
    function renderState(s) {
      document.getElementById('phase').textContent = s.phase;
      document.getElementById('identity').textContent = s.jid ? `${s.pushName || ''} (${s.jid})` : '';
      document.getElementById('qr').innerHTML = s.qr ? `<img src="${s.qr}" alt="WhatsApp Pairing QR" />` : '';
    }
    async function post(url, body) {
      const res = await fetch(url, {
        method: 'POST',
        headers: body ? {'Content-Type': 'application/json'} : {},
        body: body ? JSON.stringify(body) : undefined
      });
      const data = await res.json();
      if (!res.ok) alert(data.error || 'Request failed');
      else if (data.phase) renderState(data);
      return data;
    }
    function setName() { post('/api/bot/name', { name: document.getElementById('nameInput').value }); }
    function setAbout() { post('/api/bot/about', { text: document.getElementById('aboutInput').value }); }
    async function setPhoto() {
      const f = document.getElementById('photoInput').files[0];
      if (!f) return alert('Choose an image first');
      const fd = new FormData();
      fd.append('photo', f);
      const res = await fetch('/api/bot/photo', { method: 'POST', body: fd });
      const data = await res.json();
      if (!res.ok) alert(data.error || 'Upload failed');
    }
    function sendBroadcast() {
      post('/api/bot/broadcast', {
        text: document.getElementById('bcText').value,
        groupOnly: document.getElementById('bcGroupOnly').checked
      });
    }
    async function loadBroadcast() {
      const res = await fetch('/api/bot/broadcast');
      if (!res.ok) return;
      const d = await res.json();
      document.getElementById('bcCounts').textContent = `Groups: ${d.groups} · Users: ${d.users}`;
      document.getElementById('bcText').value = d.text || '';
      document.getElementById('bcGroupOnly').checked = !!d.groupOnly;
    }
    const es = new EventSource('/api/bot/events');
    es.addEventListener('bot/state', e => renderState(JSON.parse(e.data)));
    es.addEventListener('bot/broadcast', e => {
      document.getElementById('bcProgress').textContent = JSON.stringify(JSON.parse(e.data), null, 2);
    });
    loadBroadcast();
  </script>
</body>
</html>"#;
