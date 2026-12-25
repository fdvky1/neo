use std::collections::HashMap;
use std::future::Future;
use std::pin::Pin;
use std::sync::{Arc, RwLock};
use std::time::Duration;

use tracing::{info, warn};
use whatsapp_rust::prelude::*;
use whatsapp_rust::wacore::stanza::groups::GroupNotificationAction;
use whatsapp_rust::waproto::whatsapp as wa;

use crate::antirevoke;
use crate::api::PickerSessions;
use crate::context::{Ctx, message_text};
use crate::database::Database;
use crate::greeting;
use crate::msgcache::MsgCache;

pub type BoxFuture<'a, T> = Pin<Box<dyn Future<Output = T> + Send + 'a>>;
pub type CommandFn = Arc<dyn for<'a> Fn(&'a mut Ctx) -> BoxFuture<'a, ()> + Send + Sync>;
pub type MiddlewareFn = Arc<dyn for<'a> Fn(&'a mut Ctx) -> BoxFuture<'a, bool> + Send + Sync>;

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
#[allow(dead_code)]
pub enum Permission {
    GroupOnly,
    PrivateOnly,
    GroupAdmin,
}

pub struct Command {
    pub name: &'static str,
    pub aliases: &'static [&'static str],
    pub description: &'static str,
    pub category: &'static str,
    pub usage: &'static str,
    pub example: &'static str,
    pub guide: &'static str,
    pub hidden: bool,
    pub permissions: &'static [Permission],
    pub run: CommandFn,
}

impl Command {
    pub fn detail(&self, prefix: &str) -> String {
        let p = if prefix.is_empty() { "." } else { prefix };
        let mut out = format!("📖 *{p}{}*\n{}", self.name, self.description);
        if !self.aliases.is_empty() {
            out.push_str(&format!("\n\n*Alias:* {}", self.aliases.join(", ")));
        }
        if !self.usage.is_empty() {
            out.push_str(&format!("\n*Cara pakai:* {p}{}", self.usage));
        }
        if !self.example.is_empty() {
            out.push_str(&format!("\n*Contoh:* {p}{}", self.example));
        }
        if !self.permissions.is_empty() {
            out.push_str(&format!("\n*Hanya:* {}", permission_text(self.permissions)));
        }
        if !self.guide.is_empty() {
            out.push_str(&format!("\n\n{}", self.guide));
        }
        out
    }
}

pub struct Handler {
    commands: RwLock<HashMap<String, Arc<Command>>>,
    order: RwLock<Vec<Arc<Command>>>,
    prefixes: Vec<String>,
    middlewares: RwLock<Vec<MiddlewareFn>>,
}

impl Handler {
    pub fn new(prefixes: Vec<String>) -> Self {
        let prefixes = if prefixes.is_empty() {
            vec!["!".into(), "/".into(), ".".into()]
        } else {
            prefixes
        };
        Self {
            commands: RwLock::new(HashMap::new()),
            order: RwLock::new(Vec::new()),
            prefixes,
            middlewares: RwLock::new(Vec::new()),
        }
    }

    pub fn register(&self, cmd: Command) {
        let arc = Arc::new(cmd);
        let mut cmds = self.commands.write().unwrap();
        if !cmds.contains_key(arc.name) {
            self.order.write().unwrap().push(arc.clone());
        }
        cmds.insert(arc.name.to_string(), arc.clone());
        for alias in arc.aliases {
            cmds.insert((*alias).to_string(), arc.clone());
        }
    }

    pub fn use_middleware(&self, mw: MiddlewareFn) {
        self.middlewares.write().unwrap().push(mw);
    }

    pub fn get(&self, name: &str) -> Option<Arc<Command>> {
        let key = name.trim().to_lowercase();
        self.commands.read().unwrap().get(&key).cloned()
    }

    pub fn get_commands(&self) -> Vec<Arc<Command>> {
        self.order.read().unwrap().clone()
    }

    pub fn is_command(&self, text: &str) -> bool {
        parse_command(text, &self.prefixes).is_some()
    }

    pub async fn handle_event(
        self: &Arc<Self>,
        event: &Event,
        client: Arc<Client>,
        db: Database,
        cache: Arc<MsgCache>,
        sessions: Arc<PickerSessions>,
    ) {
        match event {
            Event::Messages(batch) => {
                for InboundMessage { message, info, .. } in batch.iter() {
                    let h = self.clone();
                    let client = client.clone();
                    let db = db.clone();
                    let cache = cache.clone();
                    let sessions = sessions.clone();
                    let info = info.clone();
                    let raw_msg = (**message).clone();
                    tokio::spawn(async move {
                        h.process_message(client, db, cache, sessions, (*info).clone(), raw_msg)
                            .await;
                    });
                }
            }
            Event::GroupUpdate(update) => {
                let group_jid = update.group_jid.clone();
                if let GroupNotificationAction::Subject { subject, .. } = update.action.as_ref() {
                    db.track_group(&group_jid.to_string(), "", subject);
                }
                let action = update.action.clone();
                let client = client.clone();
                let db = db.clone();
                tokio::spawn(async move {
                    greeting::handle_group_update(client, db, group_jid, action.as_ref()).await;
                });
            }
            Event::Connected(_) => {
                let client = client.clone();
                let db = db.clone();
                tokio::spawn(async move {
                    sync_groups(&client, &db).await;
                });
            }
            _ => {}
        }
    }

    async fn process_message(
        self: Arc<Self>,
        client: Arc<Client>,
        db: Database,
        cache: Arc<MsgCache>,
        sessions: Arc<PickerSessions>,
        info: MessageInfo,
        raw_msg: wa::Message,
    ) {
        {
            let client = client.clone();
            let db = db.clone();
            let sessions = sessions.clone();
            let handler = self.clone();
            let info = info.clone();
            let raw_msg = raw_msg.clone();
            tokio::spawn(async move {
                antirevoke::observe(client, db, cache, sessions, handler, &info, &raw_msg).await;
            });
        }

        let text = message_text(&raw_msg).to_string();
        let parsed = parse_command(&text, &self.prefixes);
        let (prefix, cmd, args, is_cmd) = match parsed {
            Some((p, c, a)) => (p, c, a, true),
            None => (String::new(), String::new(), Vec::new(), false),
        };

        let mut ctx = Ctx::new(
            client.clone(),
            db.clone(),
            sessions,
            self.clone(),
            info.clone(),
            raw_msg,
            prefix.clone(),
            cmd.clone(),
            args,
        );

        let mws = self.middlewares.read().unwrap().clone();
        for mw in mws {
            if mw(&mut ctx).await {
                return;
            }
        }

        if !is_cmd {
            return;
        }

        let command = self.get(&cmd);
        if command.is_none() && !looks_like_command(&cmd) {
            return;
        }

        {
            let (jid, lid) = ctx.identities();
            let db = db.clone();
            let push_name = info.push_name.to_string();
            let group_jid = info.source.is_group.then(|| info.source.chat.to_string());
            tokio::task::spawn_blocking(move || {
                db.track_user(&jid, &lid, &push_name);
                if let Some(gj) = group_jid {
                    db.track_group(&gj, "", "");
                }
            });
        }

        let Some(command) = command else {
            return;
        };
        ctx.command_info = command.detail(&prefix);

        if let Some(err_msg) = check_permissions(&client, &command, &info).await {
            ctx.send(err_msg).await;
            return;
        }

        info!("[CMD] {} > {}{}", format_sender_info(&info), prefix, cmd);
        (command.run)(&mut ctx).await;
    }
}

pub fn parse_command(text: &str, prefixes: &[String]) -> Option<(String, String, Vec<String>)> {
    let trimmed = text.trim_start_matches(|c: char| c.is_whitespace() || is_invisible(c));
    if trimmed.is_empty() {
        return None;
    }
    for p in prefixes {
        if let Some(rest) = trimmed.strip_prefix(p.as_str()) {
            let clean = strip_invisible(rest);
            let mut parts = clean.split_whitespace();
            let first = parts.next()?;
            let args: Vec<String> = parts.map(String::from).collect();
            return Some((p.clone(), first.to_lowercase(), args));
        }
    }
    None
}

fn is_invisible(c: char) -> bool {
    matches!(c, '\u{200b}' | '\u{200c}' | '\u{200d}' | '\u{feff}')
}

fn strip_invisible(s: &str) -> String {
    s.chars().filter(|&c| !is_invisible(c)).collect()
}

pub fn looks_like_command(name: &str) -> bool {
    name.chars().count() >= 2 && name.chars().any(|c| c.is_alphabetic())
}

async fn check_permissions(
    client: &Client,
    cmd: &Command,
    info: &MessageInfo,
) -> Option<&'static str> {
    for p in cmd.permissions {
        match p {
            Permission::GroupOnly => {
                if !info.source.is_group {
                    return Some("Perintah ini hanya bisa dipakai di dalam grup.");
                }
            }
            Permission::PrivateOnly => {
                if info.source.is_group {
                    return Some("Perintah ini hanya bisa dipakai di chat pribadi.");
                }
            }
            Permission::GroupAdmin => {
                if !info.source.is_group {
                    return Some("Perintah ini hanya bisa dipakai di dalam grup.");
                }
                if !is_group_admin(client, info).await {
                    return Some("Perintah ini hanya bisa dipakai oleh admin grup.");
                }
            }
        }
    }
    None
}

async fn is_group_admin(client: &Client, info: &MessageInfo) -> bool {
    let Ok(Ok(meta)) = tokio::time::timeout(
        Duration::from_secs(8),
        client.groups().fetch_metadata(&info.source.chat),
    )
    .await
    else {
        return false;
    };

    let sender = info.source.sender.to_non_ad();
    let alt = info.source.sender_alt.as_ref().map(|j| j.to_non_ad());
    for participant in &meta.participants {
        if !participant.participant_type.is_admin() {
            continue;
        }
        let candidates = [
            Some(participant.jid.to_non_ad()),
            participant.phone_number.as_ref().map(|j| j.to_non_ad()),
            participant.lid.as_ref().map(|j| j.to_non_ad()),
        ];
        for cand in candidates.into_iter().flatten() {
            if cand == sender || alt.as_ref().is_some_and(|a| a == &cand) {
                return true;
            }
        }
    }
    false
}

fn permission_text(perms: &[Permission]) -> String {
    perms
        .iter()
        .map(|p| match p {
            Permission::GroupOnly => "grup",
            Permission::PrivateOnly => "chat pribadi",
            Permission::GroupAdmin => "admin grup",
        })
        .collect::<Vec<_>>()
        .join(", ")
}

async fn sync_groups(client: &Client, db: &Database) {
    match client.groups().list_participating().await {
        Ok(groups) => {
            for g in groups {
                let name = g.subject.unwrap_or_default();
                db.track_group(&g.id.to_string(), "", &name);
            }
        }
        Err(e) => warn!("[GROUP] failed to load joined groups: {}", e),
    }
}

fn format_sender_info(info: &MessageInfo) -> String {
    let sender = info.source.sender.to_non_ad();
    if info.source.is_group {
        format!("[{}] {}", info.source.chat, sender)
    } else {
        sender.to_string()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_parse_command() {
        let prefixes = vec!["!".into(), "/".into(), ".".into()];
        let (p, c, a) = parse_command("\u{200b}  /Sticker Pack|Me", &prefixes).unwrap();
        assert_eq!(p, "/");
        assert_eq!(c, "sticker");
        assert_eq!(a, vec!["Pack|Me"]);

        assert!(looks_like_command("dl"));
        assert!(!looks_like_command("5"));
        assert!(!looks_like_command(".."));
    }
}
