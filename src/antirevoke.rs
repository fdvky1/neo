use std::sync::Arc;

use tracing::warn;
use whatsapp_rust::prelude::*;
use whatsapp_rust::waproto::whatsapp as wa;

use crate::api::PickerSessions;
use crate::context::{Ctx, parse_jid, unwrap_message};
use crate::core::Handler;
use crate::database::Database;
use crate::msgcache::{CachedEntry, MsgCache};

pub async fn observe(
    client: Arc<Client>,
    db: Database,
    cache: Arc<MsgCache>,
    sessions: Arc<PickerSessions>,
    handler: Arc<Handler>,
    info: &MessageInfo,
    raw_msg: &wa::Message,
) {
    if is_revoke(raw_msg) {
        handle_revoke(client, db, cache, sessions, handler, info, raw_msg).await;
        return;
    }

    if raw_msg.protocol_message.is_set() {
        return;
    }

    if info.source.is_from_me || !info.source.is_group {
        return;
    }

    let chat = info.source.chat.to_string();
    let msg_id = info.id.to_string();
    cache.put(
        &chat,
        &msg_id,
        CachedEntry {
            message: unwrap_message(raw_msg).clone(),
            sender: info.source.sender.to_non_ad().to_string(),
            push_name: info.push_name.to_string(),
            timestamp_ms: info.timestamp.as_millis(),
        },
    );
}

fn is_revoke(m: &wa::Message) -> bool {
    m.protocol_message
        .as_option()
        .and_then(|p| p.r#type)
        .is_some_and(|t| t == wa::message::protocol_message::Type::Revoke)
}

async fn handle_revoke(
    client: Arc<Client>,
    db: Database,
    cache: Arc<MsgCache>,
    sessions: Arc<PickerSessions>,
    handler: Arc<Handler>,
    info: &MessageInfo,
    raw_msg: &wa::Message,
) {
    let Some(key) = raw_msg
        .protocol_message
        .as_option()
        .and_then(|p| p.key.as_option())
    else {
        return;
    };

    let chat = info.source.chat.to_string();
    if !db.anti_revoke_enabled(&chat) {
        return;
    }
    if info.source.is_from_me {
        return;
    }
    let Some(revoked_id) = key.id.as_deref().filter(|s| !s.is_empty()) else {
        return;
    };

    if let Some(remote) = key.remote_jid.as_deref().filter(|s| !s.is_empty()) {
        if !same_chat(remote, &info.source.chat) {
            return;
        }
    }

    let Some(entry) = cache.get(&chat, revoked_id) else {
        return;
    };
    cache.delete(&chat, revoked_id);

    let info_clone = info.clone();
    let raw_clone = raw_msg.clone();
    tokio::spawn(async move {
        let ctx = Ctx::new(
            client,
            db,
            sessions,
            handler,
            info_clone,
            raw_clone,
            String::new(),
            String::new(),
            Vec::new(),
        );
        let deleter = if !ctx.info.push_name.is_empty() {
            ctx.info.push_name.to_string()
        } else if !entry.push_name.is_empty() {
            entry.push_name.clone()
        } else {
            let user = entry.sender.split('@').next().unwrap_or(&entry.sender);
            format!("+{user}")
        };
        let header = format!("🚫 *Pesan dihapus oleh {deleter}*\n\n");
        if let Err(err) = ctx.resend_message(&entry.message, &header).await {
            warn!("antirevoke: resend {} in {}: {}", entry.sender, chat, err);
            ctx.send(format!(
                "🚫 Pesan {deleter} dihapus, tapi isinya tidak tersimpan."
            ))
            .await;
        }
    });
}

fn same_chat(remote: &str, chat: &Jid) -> bool {
    match parse_jid(remote) {
        Some(parsed) => parsed.to_non_ad() == chat.to_non_ad(),
        None => remote == chat.to_string(),
    }
}
