use std::sync::Mutex;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use serde::{Deserialize, Serialize};
use whatsapp_rust::prelude::ProtoMessage;
use whatsapp_rust::waproto::whatsapp::Message;

use crate::database::Database;

const TTL_MS: i64 = 60 * 60 * 1000; // 1 hour
const SWEEP_PERIOD: Duration = Duration::from_secs(60);

#[derive(Debug, Clone)]
pub struct CachedEntry {
    pub message: Message,
    pub sender: String,
    pub push_name: String,
    pub timestamp_ms: i64,
}

#[derive(Serialize, Deserialize)]
struct StoredEntry {
    sender: String,
    push_name: String,
    timestamp_ms: i64,
    stored_at_ms: i64,
    message: Vec<u8>,
}

pub struct MsgCache {
    db: Database,
    last_sweep: Mutex<Instant>,
}

impl MsgCache {
    pub fn new(db: Database) -> Self {
        Self {
            db,
            last_sweep: Mutex::new(Instant::now()),
        }
    }

    pub fn put(&self, chat_jid: &str, msg_id: &str, entry: CachedEntry) {
        if chat_jid.is_empty() || msg_id.is_empty() {
            return;
        }
        let now_ms = now_unix_ms();
        let stored = StoredEntry {
            sender: entry.sender,
            push_name: entry.push_name,
            timestamp_ms: entry.timestamp_ms,
            stored_at_ms: now_ms,
            message: entry.message.encode_to_vec(),
        };
        if let Ok(blob) = serde_json::to_vec(&stored) {
            self.db.put_cached_message(chat_jid, msg_id, &blob, now_ms);
        }
        self.maybe_sweep(now_ms);
    }

    pub fn get(&self, chat_jid: &str, msg_id: &str) -> Option<CachedEntry> {
        if chat_jid.is_empty() || msg_id.is_empty() {
            return None;
        }
        let (blob, stored_at_ms) = self.db.get_cached_message(chat_jid, msg_id)?;
        let now_ms = now_unix_ms();
        if now_ms - stored_at_ms > TTL_MS {
            self.db.delete_cached_message(chat_jid, msg_id);
            return None;
        }
        let stored: StoredEntry = serde_json::from_slice(&blob).ok()?;
        if now_ms - stored.stored_at_ms > TTL_MS {
            self.db.delete_cached_message(chat_jid, msg_id);
            return None;
        }
        let mut slice = stored.message.as_slice();
        let message = Message::decode(&mut slice).ok()?;
        Some(CachedEntry {
            message,
            sender: stored.sender,
            push_name: stored.push_name,
            timestamp_ms: stored.timestamp_ms,
        })
    }

    pub fn delete(&self, chat_jid: &str, msg_id: &str) {
        if chat_jid.is_empty() || msg_id.is_empty() {
            return;
        }
        self.db.delete_cached_message(chat_jid, msg_id);
    }

    fn maybe_sweep(&self, now_ms: i64) {
        let mut last = self.last_sweep.lock().unwrap();
        if last.elapsed() >= SWEEP_PERIOD {
            *last = Instant::now();
            drop(last);
            self.db.prune_cached_messages(now_ms - TTL_MS);
        }
    }
}

fn now_unix_ms() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis() as i64)
        .unwrap_or(0)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_msgcache_roundtrip() {
        let db = Database::open_in_memory().unwrap();
        let cache = MsgCache::new(db);
        let mut msg = Message::default();
        msg.conversation = Some("halo rahasia".into());
        cache.put(
            "123@g.us",
            "MSG1",
            CachedEntry {
                message: msg,
                sender: "628123@s.whatsapp.net".into(),
                push_name: "Budi".into(),
                timestamp_ms: 1_700_000_000_000,
            },
        );
        let got = cache.get("123@g.us", "MSG1").unwrap();
        assert_eq!(got.message.conversation.as_deref(), Some("halo rahasia"));
        assert_eq!(got.push_name, "Budi");

        cache.delete("123@g.us", "MSG1");
        assert!(cache.get("123@g.us", "MSG1").is_none());
    }
}
