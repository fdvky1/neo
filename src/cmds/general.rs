use std::collections::{HashMap, HashSet};
use std::sync::Arc;

use chrono::Timelike;
use chrono_tz::Asia::Jakarta;

use crate::context::{Ctx, get_context_info, message_text, parse_jid};
use crate::core::{Command, Handler};

pub fn register(handler: &Handler) {
    handler.register(Command {
        name: "afk",
        aliases: &["brb"],
        category: "general",
        description: "Menandai diri sedang AFK",
        usage: "afk <alasan>",
        example: "afk makan dulu",
        guide: "Setelah AFK, orang yang mention atau membalas pesanmu akan mendapat balasan otomatis berisi alasan. Kirim pesan apa pun untuk kembali aktif.\nTanpa perintah pun bisa: cukup ketik `brb <alasan>`.",
        hidden: false,
        permissions: &[],
        run: Arc::new(|ctx| {
            Box::pin(async move {
                let reason = ctx.full_args();
                set_afk(ctx, &reason).await;
            })
        }),
    });

    handler.register(Command {
        name: "help",
        aliases: &["?", "h", "menu"],
        category: "general",
        description: "Menampilkan daftar perintah bot",
        usage: "",
        example: "",
        guide: "",
        hidden: false,
        permissions: &[],
        run: Arc::new(|ctx| Box::pin(run_help(ctx))),
    });

    handler.register(Command {
        name: "guide",
        aliases: &["panduan", "cara", "usage"],
        category: "general",
        description: "Menampilkan panduan lengkap pemakaian satu perintah",
        usage: "guide <perintah>",
        example: "guide sticker",
        guide: "",
        hidden: true,
        permissions: &[],
        run: Arc::new(|ctx| Box::pin(run_guide(ctx))),
    });

    handler.register(Command {
        name: "list",
        aliases: &["daftar", "commands"],
        category: "general",
        description: "Menampilkan daftar perintah beserta kegunaannya",
        usage: "",
        example: "",
        guide: "",
        hidden: true,
        permissions: &[],
        run: Arc::new(|ctx| Box::pin(run_list(ctx))),
    });

    handler.use_middleware(Arc::new(|ctx| Box::pin(afk_middleware(ctx))));
}

async fn set_afk(ctx: &Ctx, reason: &str) {
    let reason = reason.trim();
    let (jid, lid) = ctx.identities();
    ctx.db
        .set_afk(&jid, &lid, &ctx.info.push_name, true, reason);

    let name = ctx.sender_name();
    let mut text = format!("💤 *{name}* sedang AFK");
    if !reason.is_empty() {
        text.push_str(&format!("\n📝 Alasan: {reason}"));
    }
    ctx.reply(text).await;
}

async fn afk_middleware(ctx: &mut Ctx) -> bool {
    if ctx.is_from_me() {
        return false;
    }

    let text = message_text(&ctx.raw_message).trim().to_string();
    if text.is_empty() {
        return false;
    }

    if let Some(reason) = parse_brb(&text) {
        set_afk(ctx, &reason).await;
        return true;
    }

    if !matches!(ctx.cmd.as_str(), "afk" | "brb") {
        let (jid, lid) = ctx.identities();
        if ctx.db.load_afk(&jid, &lid).enabled {
            ctx.db.set_afk(&jid, &lid, &ctx.info.push_name, false, "");
            ctx.reply(format!("👋 Selamat datang kembali, *{}*!", ctx.sender_name()))
                .await;
        }
    }

    if ctx.cmd.is_empty() {
        notify_afk_mentions(ctx).await;
    }
    false
}

pub fn parse_brb(text: &str) -> Option<String> {
    let lower = text.to_lowercase();
    if lower == "brb" {
        return Some(String::new());
    }
    if lower.starts_with("brb ") || lower.starts_with("brb\t") {
        return Some(text[3..].trim().to_string());
    }
    None
}

async fn notify_afk_mentions(ctx: &Ctx) {
    let Some(info) = get_context_info(&ctx.message) else {
        return;
    };

    let mut targets = Vec::new();
    let mut seen = HashSet::new();

    let mut add = |raw: &str| {
        if let Some(jid) = parse_jid(raw) {
            let clean = jid.to_non_ad();
            let s = clean.to_string();
            if seen.insert(s) {
                targets.push(clean);
            }
        }
    };

    for raw in &info.mentioned_jid {
        add(raw);
    }
    if let Some(part) = info.participant.as_deref() {
        add(part);
    }

    for target in targets {
        let (state, mut name) = ctx.db.load_afk_any(&target.to_string());
        if !state.enabled {
            continue;
        }
        if name.is_empty() {
            name = format!("+{}", target.user);
        }
        let mut text = format!("💤 *{name}* sedang AFK");
        if !state.reason.is_empty() {
            text.push_str(&format!("\n📝 Alasan: {}", state.reason));
        }
        ctx.reply(text).await;
    }
}

fn commands_by_category(handler: &Handler) -> (Vec<String>, HashMap<String, Vec<Arc<Command>>>) {
    let mut cats = Vec::new();
    let mut by_cat: HashMap<String, Vec<Arc<Command>>> = HashMap::new();
    for cmd in handler.get_commands() {
        if cmd.hidden || cmd.category == "owner" {
            continue;
        }
        let cat = if cmd.category.is_empty() {
            "general".to_string()
        } else {
            cmd.category.to_string()
        };
        if !by_cat.contains_key(&cat) {
            cats.push(cat.clone());
        }
        by_cat.entry(cat).or_default().push(cmd);
    }
    (cats, by_cat)
}

async fn run_help(ctx: &mut Ctx) {
    let hour = chrono::Utc::now().with_timezone(&Jakarta).hour();
    let greeting = match hour {
        4..12 => "Selamat pagi",
        12..18 => "Selamat siang",
        _ => "Selamat malam",
    };

    let push_name = if ctx.info.push_name.is_empty() {
        "User".to_string()
    } else {
        ctx.info.push_name.to_string()
    };
    let prefix = ctx.prefix();

    let (cats, by_cat) = commands_by_category(&ctx.handler);
    let mut out = format!("{greeting} *{push_name}* 👋\n📬 Daftar perintah bot:\n");
    for cat in cats {
        let mut names: Vec<&str> = by_cat[&cat].iter().map(|c| c.name).collect();
        names.sort_unstable();
        out.push_str(&format!("\n*📃{}*\n", cat.to_uppercase()));
        for (i, name) in names.iter().enumerate() {
            let branch = if i == names.len() - 1 { "└" } else { "├" };
            out.push_str(&format!("{branch} {prefix}{name}\n"));
        }
    }
    ctx.reply(out).await;
}

async fn run_guide(ctx: &mut Ctx) {
    let target = ctx.arg(0).to_lowercase();
    if target.is_empty() {
        ctx.reply(format!(
            "📖 Contoh: {}guide sticker\nDaftar perintah: {}list",
            ctx.prefix(),
            ctx.prefix()
        ))
        .await;
        return;
    }
    let Some(cmd) = ctx.handler.get(&target) else {
        ctx.reply(format!(
            "❓ Perintah *{target}* tidak ditemukan.\nKetik {}list untuk melihat daftar perintah.",
            ctx.prefix()
        ))
        .await;
        return;
    };
    ctx.reply(cmd.detail(ctx.prefix())).await;
}

async fn run_list(ctx: &mut Ctx) {
    let (cats, by_cat) = commands_by_category(&ctx.handler);
    let mut out = String::from("📚 *Daftar perintah*\n");
    for cat in cats {
        out.push_str(&format!("\n*{}*\n", cat.to_uppercase()));
        for cmd in &by_cat[&cat] {
            out.push_str(&format!("• {}{} — {}\n", ctx.prefix(), cmd.name, cmd.description));
        }
    }
    out.push_str(&format!(
        "\nKetik {}guide <perintah> untuk contoh pemakaian.",
        ctx.prefix()
    ));
    ctx.reply(out).await;
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_parse_brb() {
        assert_eq!(parse_brb("brb"), Some(String::new()));
        assert_eq!(parse_brb("BRB makan siang"), Some("makan siang".into()));
        assert_eq!(parse_brb("brb123"), None);
    }
}
