mod antirevoke;
mod api;
mod bot;
mod broadcast;
mod cmds;
mod context;
mod core;
mod database;
mod greeting;
mod helper;
mod msgcache;
mod web;

use std::sync::Arc;

use anyhow::Result;
use tokio::sync::watch;
use tracing::info;
use tracing_subscriber::EnvFilter;

use crate::api::PickerSessions;
use crate::bot::BotManager;
use crate::core::Handler;
use crate::database::Database;
use crate::msgcache::MsgCache;

#[tokio::main]
async fn main() -> Result<()> {
    let _ = dotenvy::dotenv();

    tracing_subscriber::fmt()
        .with_env_filter(
            EnvFilter::try_from_default_env().unwrap_or_else(|_| EnvFilter::new("info")),
        )
        .init();

    let data_dir = std::env::var("PB_DATA_DIR").unwrap_or_else(|_| "./data/pb".to_string());
    let db = Database::open(&data_dir)?;

    let admin_email = std::env::var("PB_ADMIN_EMAIL").unwrap_or_default();
    let admin_pass = std::env::var("PB_ADMIN_PASSWORD").unwrap_or_default();
    db.ensure_superuser(&admin_email, &admin_pass);

    let handler = Arc::new(Handler::new(vec!["!".into(), "/".into(), ".".into()]));
    cmds::register_all(&handler, &db);

    let cache = Arc::new(MsgCache::new(db.clone()));
    let sessions = Arc::new(PickerSessions::new());

    let session_path =
        std::env::var("SESSION_PATH").unwrap_or_else(|_| "./data/session.db".to_string());
    let bot = BotManager::new(session_path, db.clone(), cache, sessions, handler);

    let (cancel_bc_tx, _) = watch::channel(false);
    let cancel_bc_tx = Arc::new(cancel_bc_tx);

    let http_addr = std::env::var("PB_HTTP_ADDR").unwrap_or_default();
    web::spawn_dashboard(http_addr, bot.clone(), db.clone(), cancel_bc_tx.clone());

    if let Err(e) = bot.resume(db.load_running()).await {
        tracing::error!("failed to resume bot: {}", e);
    }

    info!("neo (Rust) ready. Press Ctrl+C to shut down.");
    shutdown_signal().await;

    let _ = cancel_bc_tx.send(true);
    bot.shutdown().await;
    Ok(())
}

async fn shutdown_signal() {
    let ctrl_c = async {
        let _ = tokio::signal::ctrl_c().await;
    };
    #[cfg(unix)]
    let terminate = async {
        if let Ok(mut sig) =
            tokio::signal::unix::signal(tokio::signal::unix::SignalKind::terminate())
        {
            sig.recv().await;
        }
    };
    #[cfg(not(unix))]
    let terminate = std::future::pending::<()>();

    tokio::select! {
        _ = ctrl_c => {},
        _ = terminate => {},
    }
}
