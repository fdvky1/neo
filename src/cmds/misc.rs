use std::sync::Arc;
use std::time::Instant;

use tokio::sync::watch;

use crate::broadcast;
use crate::context::Ctx;
use crate::core::{Command, Handler};

pub fn register(handler: &Handler) {
    handler.register(Command {
        name: "ping",
        aliases: &["test", "tes", "p"],
        category: "general",
        description: "Mengecek kecepatan respons bot",
        usage: "",
        example: "",
        guide: "",
        hidden: false,
        permissions: &[],
        run: Arc::new(|ctx| Box::pin(run_ping(ctx))),
    });

    handler.register(Command {
        name: "broadcast",
        aliases: &["bc"],
        category: "owner",
        description: "Mengirim pesan ke semua chat yang tersimpan",
        usage: "broadcast [-g] <pesan>",
        example: "broadcast -g Pengumuman: bot akan maintenance malam ini",
        guide: "Tanpa `-g` pesan dikirim ke semua grup dan pengguna di database.\nDengan `-g` hanya ke grup. Hanya bisa dipakai dari akun bot sendiri.",
        hidden: false,
        permissions: &[],
        run: Arc::new(|ctx| Box::pin(run_broadcast(ctx))),
    });
}

async fn run_ping(ctx: &mut Ctx) {
    let now_ms = chrono::Utc::now().timestamp_millis();
    let msg_ms = ctx.info.timestamp.as_millis();
    let speed = (now_ms - msg_ms).max(0);
    ctx.reply(format!(
        "🏓 *Pong!*\n\n⚡ Respons: {} ms\n🦀 Runtime: rustc {} {}/{}",
        speed,
        env!("CARGO_PKG_VERSION"),
        std::env::consts::OS,
        std::env::consts::ARCH
    ))
    .await;
}

async fn run_broadcast(ctx: &mut Ctx) {
    if !ctx.is_from_me() {
        ctx.reply("⚠️ Perintah ini hanya bisa dijalankan dari akun bot sendiri.")
            .await;
        return;
    }

    let (opts, text) = broadcast::parse_flag(&ctx.arguments);
    if text.is_empty() {
        ctx.usage("Pesan tidak boleh kosong.").await;
        return;
    }

    let (groups, users) = broadcast::counts(&ctx.db);
    let targets = if opts.group_only {
        groups
    } else {
        groups + users
    };
    if targets == 0 {
        ctx.reply("Tidak ada chat tujuan.").await;
        return;
    }

    let Some(_guard) = broadcast::try_lock() else {
        ctx.reply("Broadcast sedang berjalan.").await;
        return;
    };

    let scope = if opts.group_only {
        "grup"
    } else {
        "grup dan pengguna"
    };
    ctx.send(format!(
        "📣 Mengirim ke {targets} {scope} (perkiraan {} detik)…",
        targets * broadcast::GAP.as_secs() as usize
    ))
    .await;

    let start = Instant::now();
    let (_tx, rx) = watch::channel(false);
    let res = broadcast::send_broadcast(&ctx.db, ctx.client.clone(), text, opts, rx, |_| {}).await;
    let elapsed = start.elapsed().as_secs();

    let mut summary = format!(
        "✅ Broadcast selesai dalam {}s\nTerkirim: {}\nGagal: {}",
        elapsed, res.sent, res.failed
    );
    if res.skipped > 0 {
        summary.push_str(&format!("\nDilewati (JID tidak valid): {}", res.skipped));
    }
    if res.paused > 0 {
        summary.push_str(&format!(
            "\n⏸️ Rate limit: {}x, tiap kali jeda {}s",
            res.paused,
            broadcast::DEFAULT_PAUSE.as_secs()
        ));
    }
    ctx.send(summary).await;
}
