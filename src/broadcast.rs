use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Duration;

use serde::Serialize;
use tokio::sync::watch;
use tracing::warn;
use whatsapp_rust::prelude::*;

use crate::context::{parse_jid, text_message};
use crate::database::Database;

pub const GAP: Duration = Duration::from_secs(2);
pub const DEFAULT_PAUSE: Duration = Duration::from_secs(15);

static BROADCAST_RUNNING: AtomicBool = AtomicBool::new(false);

pub struct BroadcastGuard;

impl Drop for BroadcastGuard {
    fn drop(&mut self) {
        BROADCAST_RUNNING.store(false, Ordering::Release);
    }
}

pub fn try_lock() -> Option<BroadcastGuard> {
    BROADCAST_RUNNING
        .compare_exchange(false, true, Ordering::Acquire, Ordering::Relaxed)
        .ok()
        .map(|_| BroadcastGuard)
}

#[derive(Debug, Clone, Default)]
pub struct BroadcastOptions {
    pub group_only: bool,
}

#[derive(Debug, Clone, Default, Serialize)]
pub struct BroadcastResult {
    pub groups: usize,
    pub users: usize,
    pub sent: usize,
    pub failed: usize,
    pub skipped: usize,
    pub done: usize,
    pub total: usize,
    pub paused: usize,
}

pub fn counts(db: &Database) -> (usize, usize) {
    match db.load_targets() {
        Ok(t) => (t.groups.len(), t.users.len()),
        Err(e) => {
            warn!("broadcast: load targets: {}", e);
            (0, 0)
        }
    }
}

pub fn parse_flag(args: &[String]) -> (BroadcastOptions, String) {
    let mut opts = BroadcastOptions::default();
    let mut slice = args;
    if let Some(first) = slice.first() {
        if first.eq_ignore_ascii_case("-g") {
            opts.group_only = true;
            slice = &slice[1..];
        }
    }
    (opts, slice.join(" ").trim().to_string())
}

pub async fn send_broadcast(
    db: &Database,
    client: Arc<Client>,
    text: String,
    opts: BroadcastOptions,
    mut cancel_rx: watch::Receiver<bool>,
    report: impl Fn(BroadcastResult),
) -> BroadcastResult {
    let mut res = BroadcastResult::default();
    let targets = match db.load_targets() {
        Ok(t) => t,
        Err(e) => {
            warn!("broadcast: load targets: {}", e);
            return res;
        }
    };

    res.groups = targets.groups.len();
    let mut all = targets.groups;
    if !opts.group_only {
        res.users = targets.users.len();
        all.extend(targets.users);
    }
    res.total = all.len();

    let msg = text_message(text, None);
    for (i, raw) in all.into_iter().enumerate() {
        if i > 0 && !sleep_cancellable(&mut cancel_rx, GAP).await {
            return res;
        }

        let Some(jid) = parse_jid(&raw) else {
            res.done += 1;
            res.skipped += 1;
            report(res.clone());
            continue;
        };

        let mut rate_limited = false;
        match client.send_message(&jid, msg.clone()).await {
            Ok(_) => {
                res.sent += 1;
            }
            Err(err) => {
                let msg_err = err.to_string();
                warn!("broadcast: send {}: {}", raw, msg_err);
                res.failed += 1;
                if msg_err.contains("420")
                    || msg_err.contains("429")
                    || msg_err.contains("rate-overlimit")
                    || msg_err.contains("rate limit")
                {
                    rate_limited = true;
                }
            }
        }
        res.done += 1;
        report(res.clone());

        if rate_limited {
            res.paused += 1;
            if !sleep_cancellable(&mut cancel_rx, DEFAULT_PAUSE).await {
                return res;
            }
        }
    }

    res
}

async fn sleep_cancellable(cancel_rx: &mut watch::Receiver<bool>, d: Duration) -> bool {
    if *cancel_rx.borrow() {
        return false;
    }
    tokio::select! {
        _ = tokio::time::sleep(d) => true,
        _ = cancel_rx.changed() => false,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_parse_flag() {
        let (opts, text) = parse_flag(&["-g".into(), "halo".into(), "semua".into()]);
        assert!(opts.group_only);
        assert_eq!(text, "halo semua");

        let (opts2, text2) = parse_flag(&["pengumuman".into()]);
        assert!(!opts2.group_only);
        assert_eq!(text2, "pengumuman");
    }
}
