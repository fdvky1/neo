#![allow(dead_code)]

use std::sync::Arc;

use crate::context::Ctx;
use crate::core::{Command, Handler};

pub fn register(handler: &Handler) {
    handler.register(Command {
        name: "2048",
        aliases: &[],
        category: "minigame",
        description: "Mainkan 2048 di WhatsApp",
        usage: "",
        example: "",
        guide: "",
        hidden: false,
        permissions: &[],
        run: Arc::new(|ctx| Box::pin(send_game(ctx, "games/2048.html"))),
    });

    handler.register(Command {
        name: "minesweeper",
        aliases: &["ms"],
        category: "minigame",
        description: "Mainkan Minesweeper di WhatsApp",
        usage: "",
        example: "",
        guide: "",
        hidden: false,
        permissions: &[],
        run: Arc::new(|ctx| Box::pin(send_game(ctx, "games/minesweeper.html"))),
    });

    handler.register(Command {
        name: "tetris",
        aliases: &[],
        category: "minigame",
        description: "Mainkan Tetris di WhatsApp",
        usage: "",
        example: "",
        guide: "",
        hidden: false,
        permissions: &[],
        run: Arc::new(|ctx| Box::pin(send_game(ctx, "games/tetris.html"))),
    });
}

async fn send_game(ctx: &mut Ctx, path: &str) {
    let html = match tokio::fs::read_to_string(path).await {
        Ok(s) => s,
        Err(e) => {
            ctx.reply(format!("❌ Gagal membuka game: {e}")).await;
            return;
        }
    };
    if let Err(e) = ctx.send_interactive_html(&html).await {
        ctx.reply(format!("❌ Gagal mengirim game: {e}")).await;
    }
}
