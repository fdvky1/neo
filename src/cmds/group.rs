use std::collections::HashMap;
use std::sync::{Arc, OnceLock, RwLock};

use crate::context::{Ctx, message_text};
use crate::core::{Command, Handler, Permission};
use crate::database::Database;

static FILTER_CACHE: OnceLock<RwLock<HashMap<String, HashMap<String, String>>>> = OnceLock::new();

fn cache() -> &'static RwLock<HashMap<String, HashMap<String, String>>> {
    FILTER_CACHE.get_or_init(|| RwLock::new(HashMap::new()))
}

pub fn load_cache(db: &Database) {
    let loaded = db.load_filters();
    *cache().write().unwrap() = loaded;
}

pub fn register(handler: &Handler, db: &Database) {
    load_cache(db);

    handler.register(Command {
        name: "filter",
        aliases: &["f"],
        description: "Membuat balasan otomatis untuk kata kunci di grup",
        category: "Group",
        usage: "filter add <kata>|<balasan>  |  filter del <kata>",
        example: "filter add rules|Baca rules dulu ya",
        guide: "",
        hidden: false,
        permissions: &[Permission::GroupOnly],
        run: Arc::new(|ctx| Box::pin(handle_filter(ctx))),
    });

    handler.register(Command {
        name: "enable",
        aliases: &["on", "aktifkan"],
        description: "Menyalakan fitur grup (welcome/leave/antirevoke)",
        category: "Group",
        usage: "enable <welcome|leave|antirevoke|both>",
        example: "enable welcome",
        guide: "`welcome` mengirim kartu sambutan saat ada member baru, `leave` mengirim kartu perpisahan saat member keluar, `antirevoke` mengirim ulang pesan yang dihapus member. Teks greeting bisa diubah dengan `set welcome|leave <teks>`.",
        hidden: false,
        permissions: &[Permission::GroupOnly, Permission::GroupAdmin],
        run: Arc::new(|ctx| Box::pin(greeting_toggle(ctx, true))),
    });

    handler.register(Command {
        name: "disable",
        aliases: &["off", "matikan"],
        description: "Mematikan fitur grup (welcome/leave/antirevoke)",
        category: "Group",
        usage: "disable <welcome|leave|antirevoke|both>",
        example: "disable leave",
        guide: "Kebalikan dari `enable`; statusnya bisa dicek dengan `status greeting`.",
        hidden: false,
        permissions: &[Permission::GroupOnly, Permission::GroupAdmin],
        run: Arc::new(|ctx| Box::pin(greeting_toggle(ctx, false))),
    });

    handler.register(Command {
        name: "set",
        aliases: &["atur", "setting"],
        description: "Mengubah teks sambutan masuk atau keluar",
        category: "Group",
        usage: "set <welcome|leave> <teks>",
        example: "set welcome Halo @%number%, selamat datang di %subject%!",
        guide: "Placeholder yang tersedia: `%number%`/`%user%` (nomor member), `%subject%` (nama grup). Awali dengan `@%number%` agar member di-mention. Tanpa teks, teks kembali ke bawaan.",
        hidden: false,
        permissions: &[Permission::GroupOnly, Permission::GroupAdmin],
        run: Arc::new(|ctx| Box::pin(handle_set(ctx))),
    });

    handler.register(Command {
        name: "status",
        aliases: &["stat"],
        description: "Menampilkan status fitur grup",
        category: "Group",
        usage: "status [greeting]",
        example: "status greeting",
        guide: "",
        hidden: false,
        permissions: &[Permission::GroupOnly],
        run: Arc::new(|ctx| Box::pin(handle_status(ctx))),
    });

    handler.use_middleware(Arc::new(|ctx| Box::pin(filter_middleware(ctx))));
}

fn filter_usage(prefix: &str) -> String {
    format!(
        "📋 *Filter grup*\nFilter membalas otomatis saat ada yang mengetik kata kuncinya.\n\n*Menambah / mengubah:*\n{prefix} filter add <kata>|<balasan>\n\n*Melihat semua:*\n{prefix} filter list\n\n*Menghapus:*\n{prefix} filter del <kata>\n\n*Contoh:*\n{prefix} filter add rules|Baca rules dulu ya, pin di atas."
    )
}

pub fn parse_filter(payload: &str) -> Result<(String, String), &'static str> {
    let Some((k, v)) = payload.split_once('|') else {
        return Err("Format filter salah. Pisahkan kata dan balasan dengan tanda *|*.");
    };
    let key = k.trim().to_lowercase();
    let content = v.trim().to_string();
    if key.is_empty() || content.is_empty() {
        return Err("Kata kunci atau balasan tidak boleh kosong.");
    }
    Ok((key, content))
}

async fn handle_filter(ctx: &mut Ctx) {
    let action = ctx.arg(0).to_lowercase();
    let payload = ctx.args_from(1).trim().to_string();
    let chat_id = ctx.chat_jid().to_string();

    match action.as_str() {
        "add" => match parse_filter(&payload) {
            Ok((key, content)) => {
                ctx.db.save_filter(&chat_id, &key, &content);
                cache()
                    .write()
                    .unwrap()
                    .entry(chat_id)
                    .or_default()
                    .insert(key.clone(), content);
                ctx.reply(format!(
                    "✅ Filter *{key}* disimpan. Bot akan membalas pesan yang cocok."
                ))
                .await;
            }
            Err(msg) => ctx.usage(msg).await,
        },
        "del" | "delete" | "remove" => {
            let key = payload.to_lowercase();
            if key.is_empty() {
                ctx.usage("Kata kunci yang mau dihapus belum dikirim.").await;
                return;
            }
            ctx.db.delete_filter(&chat_id, &key);
            if let Some(m) = cache().write().unwrap().get_mut(&chat_id) {
                m.remove(&key);
            }
            ctx.reply(format!("🗑️ Filter *{key}* dihapus.")).await;
        }
        "list" => {
            let mut keys: Vec<String> = cache()
                .read()
                .unwrap()
                .get(&chat_id)
                .map(|m| m.keys().cloned().collect())
                .unwrap_or_default();
            keys.sort();
            if keys.is_empty() {
                ctx.reply(format!(
                    "Belum ada filter di grup ini.\n\n{}",
                    filter_usage(ctx.prefix())
                ))
                .await;
                return;
            }
            ctx.reply(format!("📋 *Filter di grup ini:*\n• {}", keys.join("\n• ")))
                .await;
        }
        _ => {
            ctx.reply(format!(
                "⚠️ Aksi *{action}* tidak dikenal. Pakai *add*, *del*, atau *list*.\n\n{}",
                filter_usage(ctx.prefix())
            ))
            .await;
        }
    }
}

async fn filter_middleware(ctx: &mut Ctx) -> bool {
    if !ctx.is_group() {
        return false;
    }
    let text = message_text(&ctx.raw_message);
    if text.is_empty() || ctx.handler.is_command(text) {
        return false;
    }
    let lower = text.trim().to_lowercase();
    let chat_id = ctx.chat_jid().to_string();
    let matched = cache()
        .read()
        .unwrap()
        .get(&chat_id)
        .and_then(|m| m.get(&lower))
        .cloned();
    if let Some(content) = matched {
        ctx.reply(content).await;
        return true;
    }
    false
}

#[derive(Default)]
struct GreetingOption {
    welcome: bool,
    leave: bool,
    anti_revoke: bool,
}

impl GreetingOption {
    fn label(&self) -> String {
        let mut parts = Vec::new();
        if self.welcome {
            parts.push("welcome");
        }
        if self.leave {
            parts.push("leave");
        }
        if self.anti_revoke {
            parts.push("antirevoke");
        }
        parts.join("* dan *")
    }
}

fn parse_greeting_option(arg: &str) -> Option<GreetingOption> {
    match arg.trim().to_lowercase().as_str() {
        "welcome" | "greeting" | "sambutan" => Some(GreetingOption {
            welcome: true,
            ..Default::default()
        }),
        "leave" | "keluar" => Some(GreetingOption {
            leave: true,
            ..Default::default()
        }),
        "antirevoke" | "anti-revoke" | "antihapus" | "antidelete" => Some(GreetingOption {
            anti_revoke: true,
            ..Default::default()
        }),
        "both" | "semua" | "all" => Some(GreetingOption {
            welcome: true,
            leave: true,
            ..Default::default()
        }),
        _ => None,
    }
}

fn on_off(v: bool) -> &'static str {
    if v { "aktif ✅" } else { "nonaktif ❌" }
}

async fn greeting_status(ctx: &Ctx) {
    let jid = ctx.chat_jid().to_string();
    let cfg = ctx.db.load_greeting(&jid);
    let anti = ctx.db.anti_revoke_enabled(&jid);
    let p = ctx.prefix();
    ctx.reply(format!(
        "📋 *Status fitur grup*\nWelcome: {}\nLeave: {}\nAnti-revoke: {}\n\nAktifkan: {p}enable <fitur>\nMatikan: {p}disable <fitur>\nUbah teks: {p}set <welcome|leave> <teks>",
        on_off(cfg.welcome),
        on_off(cfg.leave),
        on_off(anti)
    ))
    .await;
}

async fn greeting_toggle(ctx: &mut Ctx, on: bool) {
    let arg = ctx.arg(0).to_string();
    if arg.eq_ignore_ascii_case("status") {
        greeting_status(ctx).await;
        return;
    }
    if arg.is_empty() {
        ctx.usage("Fitur yang mau diubah belum disebut.").await;
        return;
    }
    let Some(opt) = parse_greeting_option(&arg) else {
        ctx.usage(&format!("Fitur *{arg}* tidak dikenal.")).await;
        return;
    };
    let jid = ctx.chat_jid().to_string();
    ctx.db.set_greeting_enabled(
        &jid,
        opt.welcome.then_some(on),
        opt.leave.then_some(on),
    );
    if opt.anti_revoke {
        ctx.db.set_anti_revoke(&jid, on);
    }
    if on {
        ctx.reply(format!("✅ *{}* aktif.", opt.label())).await;
    } else {
        ctx.reply(format!("🛑 *{}* nonaktif.", opt.label())).await;
    }
}

async fn handle_set(ctx: &mut Ctx) {
    let arg = ctx.arg(0).to_lowercase();
    let text = ctx.args_from(1).trim().to_string();
    match arg.as_str() {
        "welcome" | "sambutan" => set_greeting_text(ctx, "welcome_text", "welcome", &text).await,
        "leave" | "keluar" => set_greeting_text(ctx, "leave_text", "leave", &text).await,
        "status" => greeting_status(ctx).await,
        _ => ctx.usage("Pilih *welcome* atau *leave*.").await,
    }
}

async fn set_greeting_text(ctx: &Ctx, field: &str, label: &str, text: &str) {
    ctx.db
        .set_greeting_text(&ctx.chat_jid().to_string(), field, text);
    if text.is_empty() {
        ctx.reply(format!("↩️ Teks {label} direset ke bawaan."))
            .await;
    } else {
        ctx.reply(format!("✅ Teks {label} diperbarui.")).await;
    }
}

async fn handle_status(ctx: &mut Ctx) {
    if !ctx.arguments.is_empty() && !ctx.arg(0).eq_ignore_ascii_case("greeting") {
        ctx.reply("Status yang dikenal: *greeting*.").await;
        return;
    }
    greeting_status(ctx).await;
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_parse_filter() {
        let (k, v) = parse_filter("Rules | Baca pin").unwrap();
        assert_eq!(k, "rules");
        assert_eq!(v, "Baca pin");
        assert!(parse_filter("no-pipe").is_err());
    }
}
