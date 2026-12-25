use std::convert::Infallible;
use std::sync::Arc;
use std::time::Duration;

use axum::extract::{Multipart, Path, State};
use axum::http::{HeaderMap, StatusCode};
use axum::response::sse::{Event as SseEvent, KeepAlive, Sse};
use axum::response::{Html, IntoResponse, Redirect, Response};
use axum::routing::{get, patch, post};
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
use crate::cmds::group as group_cmds;
use crate::database::{BroadcastSettings, Database, FilterRow, GroupRow, SettingRow, UserRow};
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
        .route("/api/collections/wa_groups", get(list_groups).post(create_group))
        .route(
            "/api/collections/wa_groups/{id}",
            patch(update_group).delete(delete_group),
        )
        .route("/api/collections/wa_users", get(list_users).post(create_user))
        .route(
            "/api/collections/wa_users/{id}",
            patch(update_user).delete(delete_user),
        )
        .route("/api/collections/filters", get(list_filters).post(create_filter))
        .route(
            "/api/collections/filters/{id}",
            patch(update_filter).delete(delete_filter),
        )
        .route("/api/collections/settings", get(list_settings).post(upsert_setting))
        .route(
            "/api/collections/settings/{id}",
            patch(update_setting).delete(delete_setting),
        )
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

fn not_found(msg: impl Into<String>) -> Response {
    (
        StatusCode::NOT_FOUND,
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

// --- Collections CRUD Handlers ---

#[derive(Deserialize)]
struct GroupInput {
    #[serde(default)]
    jid: String,
    #[serde(default)]
    lid: String,
    #[serde(default)]
    name: String,
    #[serde(default)]
    welcome: bool,
    #[serde(default)]
    leave: bool,
    #[serde(default)]
    welcome_text: String,
    #[serde(default)]
    leave_text: String,
    #[serde(default)]
    anti_revoke: bool,
}

impl From<GroupInput> for GroupRow {
    fn from(v: GroupInput) -> Self {
        Self {
            id: 0,
            jid: v.jid,
            lid: v.lid,
            name: v.name,
            welcome: v.welcome,
            leave: v.leave,
            welcome_text: v.welcome_text,
            leave_text: v.leave_text,
            anti_revoke: v.anti_revoke,
        }
    }
}

async fn list_groups(State(st): State<WebState>, headers: HeaderMap) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    Json(st.db.list_groups()).into_response()
}

async fn create_group(
    State(st): State<WebState>,
    headers: HeaderMap,
    Json(body): Json<GroupInput>,
) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    if body.jid.trim().is_empty() && body.lid.trim().is_empty() {
        return bad_request("jid or lid is required");
    }
    match st.db.create_group(&body.into()) {
        Ok(row) => (StatusCode::CREATED, Json(row)).into_response(),
        Err(e) => bad_request(format!("create group: {e}")),
    }
}

async fn update_group(
    State(st): State<WebState>,
    headers: HeaderMap,
    Path(id): Path<i64>,
    Json(body): Json<GroupInput>,
) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    match st.db.update_group(id, &body.into()) {
        Ok(Some(row)) => Json(row).into_response(),
        Ok(None) => not_found("group record not found"),
        Err(e) => bad_request(format!("update group: {e}")),
    }
}

async fn delete_group(
    State(st): State<WebState>,
    headers: HeaderMap,
    Path(id): Path<i64>,
) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    match st.db.delete_group(id) {
        Ok(true) => StatusCode::NO_CONTENT.into_response(),
        Ok(false) => not_found("group record not found"),
        Err(e) => bad_request(format!("delete group: {e}")),
    }
}

#[derive(Deserialize)]
struct UserInput {
    #[serde(default)]
    jid: String,
    #[serde(default)]
    lid: String,
    #[serde(default)]
    push_name: String,
    #[serde(default)]
    afk: bool,
    #[serde(default)]
    afk_reason: String,
}

impl From<UserInput> for UserRow {
    fn from(v: UserInput) -> Self {
        Self {
            id: 0,
            jid: v.jid,
            lid: v.lid,
            push_name: v.push_name,
            afk: v.afk,
            afk_reason: v.afk_reason,
        }
    }
}

async fn list_users(State(st): State<WebState>, headers: HeaderMap) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    Json(st.db.list_users()).into_response()
}

async fn create_user(
    State(st): State<WebState>,
    headers: HeaderMap,
    Json(body): Json<UserInput>,
) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    if body.jid.trim().is_empty() && body.lid.trim().is_empty() {
        return bad_request("jid or lid is required");
    }
    match st.db.create_user(&body.into()) {
        Ok(row) => (StatusCode::CREATED, Json(row)).into_response(),
        Err(e) => bad_request(format!("create user: {e}")),
    }
}

async fn update_user(
    State(st): State<WebState>,
    headers: HeaderMap,
    Path(id): Path<i64>,
    Json(body): Json<UserInput>,
) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    match st.db.update_user(id, &body.into()) {
        Ok(Some(row)) => Json(row).into_response(),
        Ok(None) => not_found("user record not found"),
        Err(e) => bad_request(format!("update user: {e}")),
    }
}

async fn delete_user(
    State(st): State<WebState>,
    headers: HeaderMap,
    Path(id): Path<i64>,
) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    match st.db.delete_user(id) {
        Ok(true) => StatusCode::NO_CONTENT.into_response(),
        Ok(false) => not_found("user record not found"),
        Err(e) => bad_request(format!("delete user: {e}")),
    }
}

#[derive(Deserialize)]
struct FilterInput {
    #[serde(default)]
    group_id: String,
    #[serde(default)]
    key: String,
    #[serde(default)]
    content: String,
}

impl From<FilterInput> for FilterRow {
    fn from(v: FilterInput) -> Self {
        Self {
            id: 0,
            group_id: v.group_id,
            key: v.key,
            content: v.content,
        }
    }
}

async fn list_filters(State(st): State<WebState>, headers: HeaderMap) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    Json(st.db.list_filters()).into_response()
}

async fn create_filter(
    State(st): State<WebState>,
    headers: HeaderMap,
    Json(body): Json<FilterInput>,
) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    if body.group_id.trim().is_empty() || body.key.trim().is_empty() {
        return bad_request("group_id and key are required");
    }
    match st.db.create_filter(&body.into()) {
        Ok(row) => {
            group_cmds::load_cache(&st.db);
            (StatusCode::CREATED, Json(row)).into_response()
        }
        Err(e) => bad_request(format!("create filter: {e}")),
    }
}

async fn update_filter(
    State(st): State<WebState>,
    headers: HeaderMap,
    Path(id): Path<i64>,
    Json(body): Json<FilterInput>,
) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    if body.group_id.trim().is_empty() || body.key.trim().is_empty() {
        return bad_request("group_id and key are required");
    }
    match st.db.update_filter(id, &body.into()) {
        Ok(Some(row)) => {
            group_cmds::load_cache(&st.db);
            Json(row).into_response()
        }
        Ok(None) => not_found("filter record not found"),
        Err(e) => bad_request(format!("update filter: {e}")),
    }
}

async fn delete_filter(
    State(st): State<WebState>,
    headers: HeaderMap,
    Path(id): Path<i64>,
) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    match st.db.delete_filter_by_id(id) {
        Ok(true) => {
            group_cmds::load_cache(&st.db);
            StatusCode::NO_CONTENT.into_response()
        }
        Ok(false) => not_found("filter record not found"),
        Err(e) => bad_request(format!("delete filter: {e}")),
    }
}

#[derive(Deserialize)]
struct SettingInput {
    #[serde(default)]
    id: String,
    #[serde(default)]
    running: bool,
    #[serde(default)]
    broadcast: String,
    #[serde(default)]
    broadcast_group_only: bool,
}

async fn list_settings(State(st): State<WebState>, headers: HeaderMap) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    Json(st.db.list_settings()).into_response()
}

async fn upsert_setting(
    State(st): State<WebState>,
    headers: HeaderMap,
    Json(body): Json<SettingInput>,
) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    let id = if body.id.trim().is_empty() {
        "main".to_string()
    } else {
        body.id.trim().to_string()
    };
    let row = SettingRow {
        id,
        running: body.running,
        broadcast: body.broadcast,
        broadcast_group_only: body.broadcast_group_only,
    };
    match st.db.upsert_setting(&row) {
        Ok(saved) => (StatusCode::CREATED, Json(saved)).into_response(),
        Err(e) => bad_request(format!("save setting: {e}")),
    }
}

async fn update_setting(
    State(st): State<WebState>,
    headers: HeaderMap,
    Path(id): Path<String>,
    Json(body): Json<SettingInput>,
) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    let row = SettingRow {
        id,
        running: body.running,
        broadcast: body.broadcast,
        broadcast_group_only: body.broadcast_group_only,
    };
    match st.db.upsert_setting(&row) {
        Ok(saved) => Json(saved).into_response(),
        Err(e) => bad_request(format!("update setting: {e}")),
    }
}

async fn delete_setting(
    State(st): State<WebState>,
    headers: HeaderMap,
    Path(id): Path<String>,
) -> Response {
    if let Err(resp) = require_auth(&headers, &st.db) {
        return resp;
    }
    match st.db.delete_setting(&id) {
        Ok(true) => StatusCode::NO_CONTENT.into_response(),
        Ok(false) => not_found("setting record not found"),
        Err(e) => bad_request(format!("delete setting: {e}")),
    }
}

const DASHBOARD_HTML: &str = r#"<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>neo — Admin Dashboard</title>
<style>
  :root {
    --bg: #111315;
    --surface: #181b1f;
    --surface-2: #1f2328;
    --border: #2c3138;
    --text: #e6edf3;
    --muted: #8b949e;
    --accent: #3b82f6;
    --green-bg: rgba(34, 197, 94, 0.16);
    --green-fg: #4ade80;
    --red-bg: rgba(239, 68, 68, 0.16);
    --red-fg: #f87171;
    --pill-bg: #262b31;
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
  }
  * { box-sizing: border-box; }
  body { margin: 0; background: var(--bg); color: var(--text); height: 100vh; display: flex; flex-direction: column; overflow: hidden; font-size: 14px; }
  header { height: 48px; background: var(--surface); border-bottom: 1px solid var(--border); display: flex; align-items: center; padding: 0 16px; gap: 16px; flex-shrink: 0; }
  .brand { font-weight: 700; letter-spacing: .3px; display: flex; align-items: center; gap: 8px; }
  .brand .tag { font-size: 11px; padding: 2px 6px; border-radius: 4px; background: var(--surface-2); border: 1px solid var(--border); color: var(--muted); font-weight: 500; }
  .top-nav { display: flex; gap: 4px; }
  .top-nav button { background: transparent; border: none; color: var(--muted); padding: 6px 12px; border-radius: 6px; cursor: pointer; font-size: 13px; font-weight: 500; }
  .top-nav button:hover { color: var(--text); background: var(--surface-2); }
  .top-nav button.active { color: var(--text); background: var(--surface-2); }
  .status-pill { margin-left: auto; display: flex; align-items: center; gap: 8px; font-size: 12px; color: var(--muted); }
  .dot { width: 8px; height: 8px; border-radius: 50%; background: var(--muted); }
  .dot.online { background: var(--green-fg); }
  .dot.qr { background: #facc15; }

  .layout { display: flex; flex: 1; min-height: 0; }
  aside { width: 220px; background: var(--surface); border-right: 1px solid var(--border); padding: 14px 10px; display: flex; flex-direction: column; gap: 4px; flex-shrink: 0; overflow-y: auto; }
  aside .section-title { font-size: 11px; text-transform: uppercase; letter-spacing: .6px; color: var(--muted); padding: 8px 10px 4px; }
  .nav-item { display: flex; align-items: center; justify-content: space-between; width: 100%; background: transparent; border: none; color: var(--muted); padding: 8px 10px; border-radius: 6px; cursor: pointer; font-size: 13px; text-align: left; }
  .nav-item:hover { background: var(--surface-2); color: var(--text); }
  .nav-item.active { background: var(--surface-2); color: var(--text); font-weight: 600; }
  .nav-item .count { font-size: 11px; color: var(--muted); background: var(--bg); padding: 1px 6px; border-radius: 10px; }

  main { flex: 1; min-width: 0; display: flex; flex-direction: column; overflow: hidden; }
  .view { display: none; flex: 1; flex-direction: column; min-height: 0; overflow-y: auto; }
  .view.active { display: flex; }

  /* Collections view */
  .col-header { display: flex; align-items: center; justify-content: space-between; padding: 16px 24px 12px; gap: 12px; flex-wrap: wrap; }
  .col-title { font-size: 18px; font-weight: 600; display: flex; align-items: center; gap: 8px; }
  .col-title span.muted { color: var(--muted); font-weight: 400; }
  .col-actions { display: flex; gap: 8px; align-items: center; }
  .search-bar { padding: 0 24px 12px; }
  .search-bar input { width: 100%; background: var(--surface); border: 1px solid var(--border); color: var(--text); padding: 9px 14px; border-radius: 8px; font-size: 13px; outline: none; }
  .search-bar input:focus { border-color: var(--accent); }
  .table-wrap { flex: 1; overflow: auto; padding: 0 24px; }
  table { width: 100%; border-collapse: collapse; font-size: 13px; }
  th { position: sticky; top: 0; background: var(--bg); color: var(--muted); font-weight: 500; text-align: left; padding: 10px 12px; border-bottom: 1px solid var(--border); white-space: nowrap; }
  td { padding: 10px 12px; border-bottom: 1px solid var(--border); max-width: 280px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  tbody tr { cursor: pointer; transition: background .1s; }
  tbody tr:hover { background: var(--surface); }
  .id-pill { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; background: var(--pill-bg); padding: 2px 7px; border-radius: 4px; color: var(--text); }
  .bool-true { display: inline-block; background: var(--green-bg); color: var(--green-fg); padding: 2px 8px; border-radius: 4px; font-size: 12px; font-weight: 500; }
  .bool-false { display: inline-block; background: var(--pill-bg); color: var(--muted); padding: 2px 8px; border-radius: 4px; font-size: 12px; }
  .na { color: #555d66; font-size: 12px; }
  .col-footer { padding: 10px 24px; border-top: 1px solid var(--border); color: var(--muted); font-size: 12px; display: flex; justify-content: space-between; background: var(--bg); }

  /* Bot view */
  .bot-wrap { max-width: 820px; width: 100%; padding: 20px 24px 40px; }
  .card { background: var(--surface); border: 1px solid var(--border); border-radius: 10px; padding: 16px 20px; margin-bottom: 16px; }
  .card h2 { margin: 0 0 12px; font-size: 15px; font-weight: 600; }
  .row { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
  label.field { display: block; font-size: 12px; color: var(--muted); margin: 10px 0 4px; }
  input[type=text], textarea, input[type=file] { width: 100%; background: var(--bg); border: 1px solid var(--border); color: var(--text); padding: 8px 10px; border-radius: 6px; font-size: 13px; outline: none; font-family: inherit; }
  input[type=text]:focus, textarea:focus { border-color: var(--accent); }
  textarea { resize: vertical; min-height: 76px; }
  .btn { background: var(--surface-2); color: var(--text); border: 1px solid var(--border); padding: 7px 14px; border-radius: 6px; cursor: pointer; font-size: 13px; font-weight: 500; }
  .btn:hover { background: #292f36; }
  .btn.primary { background: var(--text); color: #111; border-color: var(--text); }
  .btn.primary:hover { opacity: .9; }
  .btn.danger { background: var(--red-bg); color: var(--red-fg); border-color: rgba(239,68,68,.35); }
  .btn.danger:hover { background: rgba(239,68,68,.26); }
  .btn.sm { padding: 4px 9px; font-size: 12px; }
  #qr img { max-width: 240px; border-radius: 8px; margin-top: 12px; background: #fff; padding: 8px; }
  pre { background: var(--bg); border: 1px solid var(--border); padding: 10px; border-radius: 6px; overflow-x: auto; font-size: 12px; margin-top: 10px; }

  /* Drawer modal */
  .backdrop { position: fixed; inset: 0; background: rgba(0,0,0,.55); display: none; justify-content: flex-end; z-index: 50; }
  .backdrop.open { display: flex; }
  .drawer { width: 460px; max-width: 100%; background: var(--surface); border-left: 1px solid var(--border); display: flex; flex-direction: column; height: 100%; }
  .drawer-head { padding: 16px 20px; border-bottom: 1px solid var(--border); display: flex; align-items: center; justify-content: space-between; }
  .drawer-head h3 { margin: 0; font-size: 16px; }
  .drawer-body { padding: 16px 20px; overflow-y: auto; flex: 1; }
  .drawer-foot { padding: 14px 20px; border-top: 1px solid var(--border); display: flex; justify-content: space-between; gap: 8px; }
  .toggle-row { display: flex; align-items: center; justify-content: space-between; padding: 10px 12px; background: var(--bg); border: 1px solid var(--border); border-radius: 6px; margin-top: 8px; }
  .toggle-row label { margin: 0; font-size: 13px; color: var(--text); }
  .toggle-row input[type=checkbox] { width: 16px; height: 16px; accent-color: var(--green-fg); cursor: pointer; }

  #toast { position: fixed; bottom: 20px; right: 20px; background: var(--surface-2); border: 1px solid var(--border); color: var(--text); padding: 10px 16px; border-radius: 8px; font-size: 13px; display: none; z-index: 100; box-shadow: 0 8px 24px rgba(0,0,0,.4); }
  #toast.err { border-color: var(--red-fg); color: var(--red-fg); }

  @media (max-width: 720px) {
    aside { width: 160px; }
    .col-header, .search-bar, .table-wrap, .col-footer { padding-left: 12px; padding-right: 12px; }
  }
</style>
</head>
<body>
  <header>
    <div class="brand">neo <span class="tag">Rust</span></div>
    <div class="top-nav">
      <button id="tab-collections" class="active" onclick="switchMode('collections')">Collections</button>
      <button id="tab-bot" onclick="switchMode('bot')">Bot</button>
    </div>
    <div class="status-pill">
      <span id="hdrDot" class="dot"></span>
      <span id="hdrPhase">loading...</span>
      <span id="hdrIdentity"></span>
    </div>
  </header>

  <div class="layout">
    <aside>
      <div class="section-title">Collections</div>
      <button class="nav-item active" id="nav-wa_groups" onclick="openCollection('wa_groups')">
        <span>wa_groups</span><span class="count" id="cnt-wa_groups">-</span>
      </button>
      <button class="nav-item" id="nav-wa_users" onclick="openCollection('wa_users')">
        <span>wa_users</span><span class="count" id="cnt-wa_users">-</span>
      </button>
      <button class="nav-item" id="nav-filters" onclick="openCollection('filters')">
        <span>filters</span><span class="count" id="cnt-filters">-</span>
      </button>
      <button class="nav-item" id="nav-settings" onclick="openCollection('settings')">
        <span>settings</span><span class="count" id="cnt-settings">-</span>
      </button>
      <div class="section-title" style="margin-top:12px">Control</div>
      <button class="nav-item" id="nav-bot" onclick="switchMode('bot')">
        <span>Bot &amp; Broadcast</span>
      </button>
    </aside>

    <main>
      <section id="view-collections" class="view active">
        <div class="col-header">
          <div class="col-title"><span class="muted">Collections /</span> <span id="colName">wa_groups</span></div>
          <div class="col-actions">
            <button class="btn" onclick="loadCurrentCollection()">Refresh</button>
            <button class="btn primary" onclick="openDrawer(null)">+ New record</button>
          </div>
        </div>
        <div class="search-bar">
          <input id="searchInput" type="text" placeholder="Search term or filter..." oninput="renderTable()" />
        </div>
        <div class="table-wrap">
          <table>
            <thead id="tblHead"></thead>
            <tbody id="tblBody"></tbody>
          </table>
        </div>
        <div class="col-footer">
          <span id="colTotal">Total: 0</span>
          <span>Click any row to edit or delete</span>
        </div>
      </section>

      <section id="view-bot" class="view">
        <div class="bot-wrap">
          <div class="card">
            <h2>WhatsApp Session</h2>
            <div class="row" style="margin-bottom:10px">
              <strong>Status:</strong> <span id="phase" class="id-pill">loading...</span>
              <span id="identity" style="color:var(--muted)"></span>
            </div>
            <div class="row">
              <button class="btn primary" onclick="botPost('/api/bot/start')">Start</button>
              <button class="btn" onclick="botPost('/api/bot/stop')">Stop</button>
              <button class="btn danger" onclick="botPost('/api/bot/logout')">Logout</button>
            </div>
            <div id="qr"></div>
          </div>

          <div class="card">
            <h2>Profile</h2>
            <label class="field">Push Name</label>
            <div class="row">
              <input id="nameInput" type="text" placeholder="Bot name" style="flex:1" />
              <button class="btn" onclick="setName()">Save Name</button>
            </div>
            <label class="field">About / Status</label>
            <div class="row">
              <input id="aboutInput" type="text" placeholder="Status text" style="flex:1" />
              <button class="btn" onclick="setAbout()">Save About</button>
            </div>
            <label class="field">Profile Photo</label>
            <div class="row">
              <input id="photoInput" type="file" accept="image/*" style="flex:1" />
              <button class="btn" onclick="setPhoto()">Upload Photo</button>
            </div>
          </div>

          <div class="card">
            <h2>Broadcast</h2>
            <div id="bcCounts" style="color:var(--muted);font-size:13px;margin-bottom:8px">Loading targets...</div>
            <textarea id="bcText" rows="4" placeholder="Broadcast message..."></textarea>
            <div class="row" style="margin-top:8px">
              <label style="display:flex;align-items:center;gap:6px;font-size:13px">
                <input id="bcGroupOnly" type="checkbox" /> Groups only
              </label>
              <button class="btn primary" style="margin-left:auto" onclick="sendBroadcast()">Send Broadcast</button>
            </div>
            <pre id="bcProgress" style="display:none"></pre>
          </div>
        </div>
      </section>
    </main>
  </div>

  <div id="drawerBackdrop" class="backdrop" onclick="if(event.target===this)closeDrawer()">
    <div class="drawer">
      <div class="drawer-head">
        <h3 id="drawerTitle">Edit record</h3>
        <button class="btn sm" onclick="closeDrawer()">✕</button>
      </div>
      <div class="drawer-body" id="drawerForm"></div>
      <div class="drawer-foot">
        <button id="drawerDeleteBtn" class="btn danger" onclick="deleteRecord()">Delete</button>
        <div class="row">
          <button class="btn" onclick="closeDrawer()">Cancel</button>
          <button class="btn primary" onclick="saveRecord()">Save</button>
        </div>
      </div>
    </div>
  </div>

  <div id="toast"></div>

<script>
const SCHEMAS = {
  wa_groups: {
    pk: 'id',
    cols: [
      { key: 'id', label: 'id', type: 'id', readonly: true },
      { key: 'jid', label: 'jid', type: 'text', placeholder: '120363...@g.us' },
      { key: 'lid', label: 'lid', type: 'text', placeholder: 'optional' },
      { key: 'name', label: 'name', type: 'text', placeholder: 'Group Name' },
      { key: 'welcome', label: 'welcome', type: 'bool' },
      { key: 'leave', label: 'leave', type: 'bool' },
      { key: 'welcome_text', label: 'welcome_text', type: 'textarea', placeholder: 'Welcome {user}!' },
      { key: 'leave_text', label: 'leave_text', type: 'textarea', placeholder: 'Goodbye {user}!' },
      { key: 'anti_revoke', label: 'anti_revoke', type: 'bool' },
    ],
  },
  wa_users: {
    pk: 'id',
    cols: [
      { key: 'id', label: 'id', type: 'id', readonly: true },
      { key: 'jid', label: 'jid', type: 'text', placeholder: '628123...@s.whatsapp.net' },
      { key: 'lid', label: 'lid', type: 'text', placeholder: 'optional @lid' },
      { key: 'push_name', label: 'push_name', type: 'text', placeholder: 'Display name' },
      { key: 'afk', label: 'afk', type: 'bool' },
      { key: 'afk_reason', label: 'afk_reason', type: 'textarea', placeholder: 'AFK reason' },
    ],
  },
  filters: {
    pk: 'id',
    cols: [
      { key: 'id', label: 'id', type: 'id', readonly: true },
      { key: 'group_id', label: 'group_id', type: 'text', placeholder: '120363...@g.us' },
      { key: 'key', label: 'key', type: 'text', placeholder: 'keyword' },
      { key: 'content', label: 'content', type: 'textarea', placeholder: 'Auto-reply content' },
    ],
  },
  settings: {
    pk: 'id',
    cols: [
      { key: 'id', label: 'id', type: 'text', placeholder: 'main', immutableOnEdit: true },
      { key: 'running', label: 'running', type: 'bool' },
      { key: 'broadcast', label: 'broadcast', type: 'textarea', placeholder: 'Last broadcast message' },
      { key: 'broadcast_group_only', label: 'broadcast_group_only', type: 'bool' },
    ],
  },
};

let currentCol = 'wa_groups';
let recordsCache = { wa_groups: [], wa_users: [], filters: [], settings: [] };
let editingRecord = null;
let toastTimer = null;

function toast(msg, isErr = false) {
  const el = document.getElementById('toast');
  el.textContent = msg;
  el.className = isErr ? 'err' : '';
  el.style.display = 'block';
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { el.style.display = 'none'; }, 3000);
}

function esc(s) {
  return String(s ?? '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
}

function switchMode(mode) {
  document.getElementById('view-collections').classList.toggle('active', mode === 'collections');
  document.getElementById('view-bot').classList.toggle('active', mode === 'bot');
  document.getElementById('tab-collections').classList.toggle('active', mode === 'collections');
  document.getElementById('tab-bot').classList.toggle('active', mode === 'bot');
  document.querySelectorAll('.nav-item').forEach(b => b.classList.remove('active'));
  if (mode === 'bot') {
    document.getElementById('nav-bot').classList.add('active');
    loadBroadcast();
  } else {
    document.getElementById('nav-' + currentCol).classList.add('active');
    loadCurrentCollection();
  }
}

function openCollection(name) {
  currentCol = name;
  document.getElementById('colName').textContent = name;
  document.getElementById('searchInput').value = '';
  switchMode('collections');
}

async function apiJson(url, opts = {}) {
  const res = await fetch(url, opts);
  if (res.status === 204) return null;
  const text = await res.text();
  let data = {};
  try { data = text ? JSON.parse(text) : {}; } catch {}
  if (!res.ok) throw new Error(data.error || ('HTTP ' + res.status));
  return data;
}

async function loadAllCounts() {
  for (const name of Object.keys(SCHEMAS)) {
    try {
      const rows = await apiJson('/api/collections/' + name);
      recordsCache[name] = Array.isArray(rows) ? rows : [];
      document.getElementById('cnt-' + name).textContent = recordsCache[name].length;
    } catch {}
  }
  renderTable();
}

async function loadCurrentCollection() {
  try {
    const rows = await apiJson('/api/collections/' + currentCol);
    recordsCache[currentCol] = Array.isArray(rows) ? rows : [];
    document.getElementById('cnt-' + currentCol).textContent = recordsCache[currentCol].length;
    renderTable();
  } catch (e) {
    toast(e.message, true);
  }
}

function renderTable() {
  const schema = SCHEMAS[currentCol];
  const rows = recordsCache[currentCol] || [];
  const q = document.getElementById('searchInput').value.trim().toLowerCase();
  const filtered = q
    ? rows.filter(r => Object.values(r).some(v => String(v ?? '').toLowerCase().includes(q)))
    : rows;

  document.getElementById('tblHead').innerHTML =
    '<tr>' + schema.cols.map(c => '<th>' + esc(c.label) + '</th>').join('') + '<th style="width:32px"></th></tr>';

  document.getElementById('tblBody').innerHTML = filtered.map(r => {
    const cells = schema.cols.map(c => {
      const val = r[c.key];
      if (c.type === 'id') return '<td><span class="id-pill">' + esc(val) + '</span></td>';
      if (c.type === 'bool') return '<td>' + (val ? '<span class="bool-true">True</span>' : '<span class="bool-false">False</span>') + '</td>';
      if (val === '' || val === null || val === undefined) return '<td><span class="na">N/A</span></td>';
      return '<td title="' + esc(val) + '">' + esc(val) + '</td>';
    }).join('');
    const pkVal = encodeURIComponent(String(r[schema.pk]));
    return '<tr onclick="openDrawerByPk(\'' + pkVal + '\')">' + cells + '<td style="color:var(--muted)">→</td></tr>';
  }).join('');

  document.getElementById('colTotal').textContent =
    q ? ('Showing ' + filtered.length + ' of ' + rows.length) : ('Total: ' + rows.length);
}

function openDrawerByPk(encodedPk) {
  const pk = decodeURIComponent(encodedPk);
  const schema = SCHEMAS[currentCol];
  const rec = (recordsCache[currentCol] || []).find(r => String(r[schema.pk]) === pk);
  openDrawer(rec || null);
}

function openDrawer(record) {
  editingRecord = record;
  const schema = SCHEMAS[currentCol];
  document.getElementById('drawerTitle').textContent =
    record ? ('Edit ' + currentCol + ' #' + record[schema.pk]) : ('New ' + currentCol + ' record');
  document.getElementById('drawerDeleteBtn').style.visibility = record ? 'visible' : 'hidden';

  const formHtml = schema.cols.map(c => {
    if (c.readonly && !record) return '';
    const val = record ? record[c.key] : (c.type === 'bool' ? false : '');
    const disabled = (c.readonly || (c.immutableOnEdit && record)) ? ' disabled' : '';
    if (c.type === 'bool') {
      return '<div class="toggle-row"><label for="f_' + c.key + '">' + esc(c.label) + '</label>' +
        '<input id="f_' + c.key + '" type="checkbox"' + (val ? ' checked' : '') + ' /></div>';
    }
    if (c.type === 'textarea') {
      return '<label class="field" for="f_' + c.key + '">' + esc(c.label) + '</label>' +
        '<textarea id="f_' + c.key + '" placeholder="' + esc(c.placeholder || '') + '"' + disabled + '>' + esc(val) + '</textarea>';
    }
    return '<label class="field" for="f_' + c.key + '">' + esc(c.label) + '</label>' +
      '<input id="f_' + c.key + '" type="text" value="' + esc(val) + '" placeholder="' + esc(c.placeholder || '') + '"' + disabled + ' />';
  }).join('');

  document.getElementById('drawerForm').innerHTML = formHtml;
  document.getElementById('drawerBackdrop').classList.add('open');
}

function closeDrawer() {
  document.getElementById('drawerBackdrop').classList.remove('open');
  editingRecord = null;
}

async function saveRecord() {
  const schema = SCHEMAS[currentCol];
  const payload = {};
  for (const c of schema.cols) {
    if (c.readonly) continue;
    const el = document.getElementById('f_' + c.key);
    if (!el) continue;
    payload[c.key] = c.type === 'bool' ? el.checked : el.value;
  }

  try {
    if (editingRecord) {
      const pk = encodeURIComponent(String(editingRecord[schema.pk]));
      await apiJson('/api/collections/' + currentCol + '/' + pk, {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      });
      toast('Record updated');
    } else {
      await apiJson('/api/collections/' + currentCol, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      });
      toast('Record created');
    }
    closeDrawer();
    await loadCurrentCollection();
  } catch (e) {
    toast(e.message, true);
  }
}

async function deleteRecord() {
  if (!editingRecord) return;
  const schema = SCHEMAS[currentCol];
  const pk = editingRecord[schema.pk];
  if (!confirm('Delete ' + currentCol + ' record #' + pk + '?')) return;
  try {
    await apiJson('/api/collections/' + currentCol + '/' + encodeURIComponent(String(pk)), {
      method: 'DELETE',
    });
    toast('Record deleted');
    closeDrawer();
    await loadCurrentCollection();
  } catch (e) {
    toast(e.message, true);
  }
}

// --- Bot Controls ---

function renderState(s) {
  document.getElementById('phase').textContent = s.phase;
  document.getElementById('hdrPhase').textContent = s.phase;
  const idStr = s.jid ? ((s.name || '') + ' (' + s.jid + ')') : '';
  document.getElementById('identity').textContent = idStr;
  document.getElementById('hdrIdentity').textContent = s.name ? ('• ' + s.name) : '';
  const dot = document.getElementById('hdrDot');
  dot.className = 'dot' + (s.phase === 'connected' ? ' online' : (s.phase === 'qr' ? ' qr' : ''));
  if (s.name && !document.getElementById('nameInput').value) {
    document.getElementById('nameInput').value = s.name;
  }
  const qr = document.getElementById('qr');
  qr.innerHTML = s.qr ? ('<p style="margin:10px 0 0;color:var(--muted)">Scan with WhatsApp:</p><img src="' + s.qr + '" />') : '';
}

async function botPost(url, body) {
  try {
    const s = await apiJson(url, {
      method: 'POST',
      headers: body ? { 'Content-Type': 'application/json' } : {},
      body: body ? JSON.stringify(body) : undefined,
    });
    renderState(s);
    toast('Done');
  } catch (e) {
    toast(e.message, true);
  }
}

const setName = () => botPost('/api/bot/name', { name: document.getElementById('nameInput').value });
const setAbout = () => botPost('/api/bot/about', { text: document.getElementById('aboutInput').value });

async function setPhoto() {
  const file = document.getElementById('photoInput').files[0];
  if (!file) return toast('Choose an image first', true);
  const fd = new FormData();
  fd.append('photo', file);
  try {
    const s = await apiJson('/api/bot/photo', { method: 'POST', body: fd });
    renderState(s);
    toast('Photo updated');
  } catch (e) {
    toast(e.message, true);
  }
}

async function loadBroadcast() {
  try {
    const d = await apiJson('/api/bot/broadcast');
    document.getElementById('bcCounts').textContent = 'Targets: ' + d.groups + ' groups, ' + d.users + ' users';
    if (!document.getElementById('bcText').value) document.getElementById('bcText').value = d.text || '';
    document.getElementById('bcGroupOnly').checked = !!d.groupOnly;
  } catch {}
}

async function sendBroadcast() {
  try {
    await apiJson('/api/bot/broadcast', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        text: document.getElementById('bcText').value,
        groupOnly: document.getElementById('bcGroupOnly').checked,
      }),
    });
    const el = document.getElementById('bcProgress');
    el.style.display = 'block';
    el.textContent = 'Broadcast started...';
    toast('Broadcast started');
  } catch (e) {
    toast(e.message, true);
  }
}

const es = new EventSource('/api/bot/events');
es.addEventListener('bot/state', ev => renderState(JSON.parse(ev.data)));
es.addEventListener('bot/broadcast', ev => {
  const el = document.getElementById('bcProgress');
  el.style.display = 'block';
  el.textContent = JSON.stringify(JSON.parse(ev.data), null, 2);
});

loadAllCounts();
loadBroadcast();
</script>
</body>
</html>
"#;
