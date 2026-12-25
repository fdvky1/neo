use std::collections::HashMap;
use std::path::Path;
use std::sync::{Arc, Mutex};

use anyhow::{Context, Result};
use rusqlite::{Connection, OptionalExtension, params};
use serde::{Deserialize, Serialize};
use tracing::info;

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct AfkState {
    pub enabled: bool,
    pub reason: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct GreetingConfig {
    pub welcome: bool,
    pub leave: bool,
    pub welcome_text: String,
    pub leave_text: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct BroadcastSettings {
    pub text: String,
    #[serde(rename = "groupOnly")]
    pub group_only: bool,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct Targets {
    pub groups: Vec<String>,
    pub users: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct UserRow {
    pub id: i64,
    pub jid: String,
    pub lid: String,
    pub push_name: String,
    pub afk: bool,
    pub afk_reason: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct GroupRow {
    pub id: i64,
    pub jid: String,
    pub lid: String,
    pub name: String,
    pub welcome: bool,
    pub leave: bool,
    pub welcome_text: String,
    pub leave_text: String,
    pub anti_revoke: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct FilterRow {
    pub id: i64,
    pub group_id: String,
    pub key: String,
    pub content: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct SettingRow {
    pub id: String,
    pub running: bool,
    pub broadcast: String,
    pub broadcast_group_only: bool,
}

#[derive(Clone)]
pub struct Database {
    conn: Arc<Mutex<Connection>>,
}

impl Database {
    pub fn open(data_dir: &str) -> Result<Self> {
        let dir = if data_dir.trim().is_empty() {
            "data"
        } else {
            data_dir
        };
        std::fs::create_dir_all(dir)
            .with_context(|| format!("failed to create data directory {dir}"))?;
        let db_path = Path::new(dir).join("neo.db");
        let conn = Connection::open(&db_path)
            .with_context(|| format!("failed to open sqlite db at {}", db_path.display()))?;
        Self::init_schema(&conn)?;
        Ok(Self {
            conn: Arc::new(Mutex::new(conn)),
        })
    }

    #[cfg(test)]
    pub fn open_in_memory() -> Result<Self> {
        let conn = Connection::open_in_memory()?;
        Self::init_schema(&conn)?;
        Ok(Self {
            conn: Arc::new(Mutex::new(conn)),
        })
    }

    fn init_schema(conn: &Connection) -> Result<()> {
        conn.execute_batch(
            r#"
            PRAGMA journal_mode = WAL;
            PRAGMA synchronous = NORMAL;
            PRAGMA busy_timeout = 5000;
            PRAGMA foreign_keys = ON;

            CREATE TABLE IF NOT EXISTS filters (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                group_id TEXT NOT NULL,
                key TEXT NOT NULL,
                content TEXT NOT NULL DEFAULT '',
                UNIQUE(group_id, key)
            );
            CREATE INDEX IF NOT EXISTS idx_filters_group ON filters(group_id);

            CREATE TABLE IF NOT EXISTS wa_users (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                jid TEXT NOT NULL DEFAULT '',
                lid TEXT NOT NULL DEFAULT '',
                push_name TEXT NOT NULL DEFAULT '',
                afk INTEGER NOT NULL DEFAULT 0,
                afk_reason TEXT NOT NULL DEFAULT ''
            );
            CREATE INDEX IF NOT EXISTS idx_users_jid ON wa_users(jid);
            CREATE INDEX IF NOT EXISTS idx_users_lid ON wa_users(lid);

            CREATE TABLE IF NOT EXISTS wa_groups (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                jid TEXT NOT NULL DEFAULT '',
                lid TEXT NOT NULL DEFAULT '',
                name TEXT NOT NULL DEFAULT '',
                welcome INTEGER NOT NULL DEFAULT 0,
                leave INTEGER NOT NULL DEFAULT 0,
                welcome_text TEXT NOT NULL DEFAULT '',
                leave_text TEXT NOT NULL DEFAULT '',
                anti_revoke INTEGER NOT NULL DEFAULT 0
            );
            CREATE INDEX IF NOT EXISTS idx_groups_jid ON wa_groups(jid);
            CREATE INDEX IF NOT EXISTS idx_groups_lid ON wa_groups(lid);

            CREATE TABLE IF NOT EXISTS settings (
                id TEXT PRIMARY KEY,
                running INTEGER NOT NULL DEFAULT 0,
                broadcast TEXT NOT NULL DEFAULT '',
                broadcast_group_only INTEGER NOT NULL DEFAULT 0
            );

            CREATE TABLE IF NOT EXISTS admin_users (
                email TEXT PRIMARY KEY,
                password_hash TEXT NOT NULL
            );

            CREATE TABLE IF NOT EXISTS msg_cache (
                chat_jid TEXT NOT NULL,
                msg_id TEXT NOT NULL,
                payload BLOB NOT NULL,
                stored_at_ms INTEGER NOT NULL,
                PRIMARY KEY (chat_jid, msg_id)
            );
            CREATE INDEX IF NOT EXISTS idx_msg_cache_stored ON msg_cache(stored_at_ms);
            "#,
        )?;
        Ok(())
    }

    pub fn ensure_superuser(&self, email: &str, password: &str) {
        if email.trim().is_empty() || password.is_empty() {
            return;
        }
        let conn = self.conn.lock().unwrap();
        let exists: bool = conn
            .query_row(
                "SELECT 1 FROM admin_users WHERE email = ?1",
                params![email],
                |_| Ok(true),
            )
            .optional()
            .ok()
            .flatten()
            .unwrap_or(false);
        if exists {
            return;
        }
        let hash = hash_password(email, password);
        if conn
            .execute(
                "INSERT INTO admin_users (email, password_hash) VALUES (?1, ?2)",
                params![email, hash],
            )
            .is_ok()
        {
            info!("[DB] dashboard admin ready for {}", email);
        }
    }

    pub fn verify_admin(&self, email: &str, password: &str) -> bool {
        let conn = self.conn.lock().unwrap();
        let expected: Option<String> = conn
            .query_row(
                "SELECT password_hash FROM admin_users WHERE email = ?1",
                params![email],
                |row| row.get(0),
            )
            .optional()
            .ok()
            .flatten();
        match expected {
            Some(stored) => stored == hash_password(email, password),
            None => false,
        }
    }

    // --- Settings ---

    pub fn load_running(&self) -> bool {
        let conn = self.conn.lock().unwrap();
        conn.query_row(
            "SELECT running FROM settings WHERE id = 'botsettings0001'",
            [],
            |row| row.get::<_, i64>(0),
        )
        .optional()
        .ok()
        .flatten()
        .map(|v| v != 0)
        .unwrap_or(false)
    }

    pub fn save_running(&self, running: bool) {
        let conn = self.conn.lock().unwrap();
        let _ = conn.execute(
            "INSERT INTO settings (id, running) VALUES ('botsettings0001', ?1)
             ON CONFLICT(id) DO UPDATE SET running = excluded.running",
            params![i64::from(running)],
        );
    }

    pub fn load_broadcast(&self) -> BroadcastSettings {
        let conn = self.conn.lock().unwrap();
        conn.query_row(
            "SELECT broadcast, broadcast_group_only FROM settings WHERE id = 'botsettings0001'",
            [],
            |row| {
                Ok(BroadcastSettings {
                    text: row.get(0)?,
                    group_only: row.get::<_, i64>(1)? != 0,
                })
            },
        )
        .optional()
        .ok()
        .flatten()
        .unwrap_or_default()
    }

    pub fn save_broadcast(&self, settings: &BroadcastSettings) {
        let conn = self.conn.lock().unwrap();
        let _ = conn.execute(
            "INSERT INTO settings (id, broadcast, broadcast_group_only) VALUES ('botsettings0001', ?1, ?2)
             ON CONFLICT(id) DO UPDATE SET broadcast = excluded.broadcast, broadcast_group_only = excluded.broadcast_group_only",
            params![settings.text, i64::from(settings.group_only)],
        );
    }

    // --- Users & Tracking ---

    fn find_user_id(conn: &Connection, jid: &str, lid: &str) -> Option<i64> {
        if !jid.is_empty() && !lid.is_empty() {
            conn.query_row(
                "SELECT id FROM wa_users WHERE jid = ?1 OR lid = ?2 LIMIT 1",
                params![jid, lid],
                |row| row.get(0),
            )
            .optional()
            .ok()
            .flatten()
        } else if !jid.is_empty() {
            conn.query_row(
                "SELECT id FROM wa_users WHERE jid = ?1 LIMIT 1",
                params![jid],
                |row| row.get(0),
            )
            .optional()
            .ok()
            .flatten()
        } else if !lid.is_empty() {
            conn.query_row(
                "SELECT id FROM wa_users WHERE lid = ?1 LIMIT 1",
                params![lid],
                |row| row.get(0),
            )
            .optional()
            .ok()
            .flatten()
        } else {
            None
        }
    }

    pub fn track_user(&self, jid: &str, lid: &str, push_name: &str) {
        if jid.is_empty() && lid.is_empty() {
            return;
        }
        let conn = self.conn.lock().unwrap();
        if let Some(id) = Self::find_user_id(&conn, jid, lid) {
            if let Ok((cur_jid, cur_lid, cur_name)) = conn.query_row(
                "SELECT jid, lid, push_name FROM wa_users WHERE id = ?1",
                params![id],
                |row| Ok((row.get::<_, String>(0)?, row.get::<_, String>(1)?, row.get::<_, String>(2)?)),
            ) {
                let new_jid = if cur_jid.is_empty() && !jid.is_empty() { jid } else { &cur_jid };
                let new_lid = if cur_lid.is_empty() && !lid.is_empty() { lid } else { &cur_lid };
                let new_name = if !push_name.is_empty() && push_name != cur_name { push_name } else { &cur_name };
                if new_jid != cur_jid || new_lid != cur_lid || new_name != cur_name {
                    let _ = conn.execute(
                        "UPDATE wa_users SET jid = ?1, lid = ?2, push_name = ?3 WHERE id = ?4",
                        params![new_jid, new_lid, new_name, id],
                    );
                }
            }
            return;
        }
        let _ = conn.execute(
            "INSERT INTO wa_users (jid, lid, push_name) VALUES (?1, ?2, ?3)",
            params![jid, lid, push_name],
        );
    }

    #[allow(dead_code)]
    pub fn update_push_name(&self, jid: &str, lid: &str, push_name: &str) {
        if push_name.is_empty() {
            return;
        }
        let conn = self.conn.lock().unwrap();
        if let Some(id) = Self::find_user_id(&conn, jid, lid) {
            let _ = conn.execute(
                "UPDATE wa_users SET push_name = ?1 WHERE id = ?2 AND push_name != ?1",
                params![push_name, id],
            );
        }
    }

    pub fn lookup_user_push_name(&self, jid: &str, lid: &str) -> String {
        if jid.is_empty() && lid.is_empty() {
            return String::new();
        }
        let conn = self.conn.lock().unwrap();
        let Some(id) = Self::find_user_id(&conn, jid, lid) else {
            return String::new();
        };
        conn.query_row(
            "SELECT push_name FROM wa_users WHERE id = ?1",
            params![id],
            |row| row.get(0),
        )
        .unwrap_or_default()
    }

    // --- AFK ---

    pub fn load_afk(&self, jid: &str, lid: &str) -> AfkState {
        if jid.is_empty() && lid.is_empty() {
            return AfkState::default();
        }
        let conn = self.conn.lock().unwrap();
        let Some(id) = Self::find_user_id(&conn, jid, lid) else {
            return AfkState::default();
        };
        conn.query_row(
            "SELECT afk, afk_reason FROM wa_users WHERE id = ?1",
            params![id],
            |row| {
                Ok(AfkState {
                    enabled: row.get::<_, i64>(0)? != 0,
                    reason: row.get(1)?,
                })
            },
        )
        .unwrap_or_default()
    }

    pub fn load_afk_any(&self, identity: &str) -> (AfkState, String) {
        if identity.is_empty() {
            return (AfkState::default(), String::new());
        }
        let conn = self.conn.lock().unwrap();
        conn.query_row(
            "SELECT afk, afk_reason, push_name FROM wa_users WHERE jid = ?1 OR lid = ?1 LIMIT 1",
            params![identity],
            |row| {
                Ok((
                    AfkState {
                        enabled: row.get::<_, i64>(0)? != 0,
                        reason: row.get(1)?,
                    },
                    row.get::<_, String>(2)?,
                ))
            },
        )
        .optional()
        .ok()
        .flatten()
        .unwrap_or_default()
    }

    pub fn set_afk(&self, jid: &str, lid: &str, push_name: &str, enabled: bool, reason: &str) {
        if jid.is_empty() && lid.is_empty() {
            return;
        }
        let conn = self.conn.lock().unwrap();
        let stored_reason = if enabled { reason } else { "" };
        if let Some(id) = Self::find_user_id(&conn, jid, lid) {
            if push_name.is_empty() {
                let _ = conn.execute(
                    "UPDATE wa_users SET afk = ?1, afk_reason = ?2 WHERE id = ?3",
                    params![i64::from(enabled), stored_reason, id],
                );
            } else {
                let _ = conn.execute(
                    "UPDATE wa_users SET afk = ?1, afk_reason = ?2, push_name = ?3 WHERE id = ?4",
                    params![i64::from(enabled), stored_reason, push_name, id],
                );
            }
            return;
        }
        let _ = conn.execute(
            "INSERT INTO wa_users (jid, lid, push_name, afk, afk_reason) VALUES (?1, ?2, ?3, ?4, ?5)",
            params![jid, lid, push_name, i64::from(enabled), stored_reason],
        );
    }

    // --- Groups, Greetings & Anti-revoke ---

    fn find_group_id(conn: &Connection, jid: &str, lid: &str) -> Option<i64> {
        if !jid.is_empty() && !lid.is_empty() {
            conn.query_row(
                "SELECT id FROM wa_groups WHERE jid = ?1 OR lid = ?2 LIMIT 1",
                params![jid, lid],
                |row| row.get(0),
            )
            .optional()
            .ok()
            .flatten()
        } else if !jid.is_empty() {
            conn.query_row(
                "SELECT id FROM wa_groups WHERE jid = ?1 LIMIT 1",
                params![jid],
                |row| row.get(0),
            )
            .optional()
            .ok()
            .flatten()
        } else if !lid.is_empty() {
            conn.query_row(
                "SELECT id FROM wa_groups WHERE lid = ?1 LIMIT 1",
                params![lid],
                |row| row.get(0),
            )
            .optional()
            .ok()
            .flatten()
        } else {
            None
        }
    }

    pub fn track_group(&self, jid: &str, lid: &str, name: &str) {
        if jid.is_empty() && lid.is_empty() {
            return;
        }
        let conn = self.conn.lock().unwrap();
        if let Some(id) = Self::find_group_id(&conn, jid, lid) {
            if let Ok((cur_jid, cur_lid, cur_name)) = conn.query_row(
                "SELECT jid, lid, name FROM wa_groups WHERE id = ?1",
                params![id],
                |row| Ok((row.get::<_, String>(0)?, row.get::<_, String>(1)?, row.get::<_, String>(2)?)),
            ) {
                let new_jid = if cur_jid.is_empty() && !jid.is_empty() { jid } else { &cur_jid };
                let new_lid = if cur_lid.is_empty() && !lid.is_empty() { lid } else { &cur_lid };
                let new_name = if !name.is_empty() && name != cur_name { name } else { &cur_name };
                if new_jid != cur_jid || new_lid != cur_lid || new_name != cur_name {
                    let _ = conn.execute(
                        "UPDATE wa_groups SET jid = ?1, lid = ?2, name = ?3 WHERE id = ?4",
                        params![new_jid, new_lid, new_name, id],
                    );
                }
            }
            return;
        }
        let _ = conn.execute(
            "INSERT INTO wa_groups (jid, lid, name) VALUES (?1, ?2, ?3)",
            params![jid, lid, name],
        );
    }

    pub fn load_greeting(&self, jid: &str) -> GreetingConfig {
        if jid.is_empty() {
            return GreetingConfig::default();
        }
        let conn = self.conn.lock().unwrap();
        conn.query_row(
            "SELECT welcome, leave, welcome_text, leave_text FROM wa_groups WHERE jid = ?1 LIMIT 1",
            params![jid],
            |row| {
                Ok(GreetingConfig {
                    welcome: row.get::<_, i64>(0)? != 0,
                    leave: row.get::<_, i64>(1)? != 0,
                    welcome_text: row.get(2)?,
                    leave_text: row.get(3)?,
                })
            },
        )
        .optional()
        .ok()
        .flatten()
        .unwrap_or_default()
    }

    pub fn set_greeting_enabled(&self, jid: &str, welcome: Option<bool>, leave: Option<bool>) {
        if jid.is_empty() {
            return;
        }
        let conn = self.conn.lock().unwrap();
        let id = match Self::find_group_id(&conn, jid, "") {
            Some(id) => id,
            None => {
                if conn
                    .execute("INSERT INTO wa_groups (jid) VALUES (?1)", params![jid])
                    .is_err()
                {
                    return;
                }
                conn.last_insert_rowid()
            }
        };
        if let Some(w) = welcome {
            let _ = conn.execute(
                "UPDATE wa_groups SET welcome = ?1 WHERE id = ?2",
                params![i64::from(w), id],
            );
        }
        if let Some(l) = leave {
            let _ = conn.execute(
                "UPDATE wa_groups SET leave = ?1 WHERE id = ?2",
                params![i64::from(l), id],
            );
        }
    }

    pub fn set_greeting_text(&self, jid: &str, field: &str, text: &str) {
        if jid.is_empty() || (field != "welcome_text" && field != "leave_text") {
            return;
        }
        let conn = self.conn.lock().unwrap();
        let id = match Self::find_group_id(&conn, jid, "") {
            Some(id) => id,
            None => {
                if conn
                    .execute("INSERT INTO wa_groups (jid) VALUES (?1)", params![jid])
                    .is_err()
                {
                    return;
                }
                conn.last_insert_rowid()
            }
        };
        let sql = if field == "welcome_text" {
            "UPDATE wa_groups SET welcome_text = ?1 WHERE id = ?2"
        } else {
            "UPDATE wa_groups SET leave_text = ?1 WHERE id = ?2"
        };
        let _ = conn.execute(sql, params![text, id]);
    }

    pub fn load_group_name(&self, jid: &str) -> String {
        if jid.is_empty() {
            return String::new();
        }
        let conn = self.conn.lock().unwrap();
        conn.query_row(
            "SELECT name FROM wa_groups WHERE jid = ?1 LIMIT 1",
            params![jid],
            |row| row.get(0),
        )
        .optional()
        .ok()
        .flatten()
        .unwrap_or_default()
    }

    pub fn anti_revoke_enabled(&self, jid: &str) -> bool {
        if jid.is_empty() {
            return false;
        }
        let conn = self.conn.lock().unwrap();
        conn.query_row(
            "SELECT anti_revoke FROM wa_groups WHERE jid = ?1 LIMIT 1",
            params![jid],
            |row| row.get::<_, i64>(0),
        )
        .optional()
        .ok()
        .flatten()
        .map(|v| v != 0)
        .unwrap_or(false)
    }

    pub fn set_anti_revoke(&self, jid: &str, enabled: bool) {
        if jid.is_empty() {
            return;
        }
        let conn = self.conn.lock().unwrap();
        let id = match Self::find_group_id(&conn, jid, "") {
            Some(id) => id,
            None => {
                if conn
                    .execute("INSERT INTO wa_groups (jid) VALUES (?1)", params![jid])
                    .is_err()
                {
                    return;
                }
                conn.last_insert_rowid()
            }
        };
        let _ = conn.execute(
            "UPDATE wa_groups SET anti_revoke = ?1 WHERE id = ?2",
            params![i64::from(enabled), id],
        );
    }

    // --- Filters ---

    pub fn load_filters(&self) -> HashMap<String, HashMap<String, String>> {
        let mut cache: HashMap<String, HashMap<String, String>> = HashMap::new();
        let conn = self.conn.lock().unwrap();
        let Ok(mut stmt) = conn.prepare("SELECT group_id, key, content FROM filters") else {
            return cache;
        };
        if let Ok(rows) = stmt.query_map([], |row| {
            Ok((
                row.get::<_, String>(0)?,
                row.get::<_, String>(1)?,
                row.get::<_, String>(2)?,
            ))
        }) {
            for row in rows.flatten() {
                cache.entry(row.0).or_default().insert(row.1, row.2);
            }
        }
        cache
    }

    pub fn save_filter(&self, chat_id: &str, key: &str, content: &str) {
        let conn = self.conn.lock().unwrap();
        let _ = conn.execute(
            "INSERT INTO filters (group_id, key, content) VALUES (?1, ?2, ?3)
             ON CONFLICT(group_id, key) DO UPDATE SET content = excluded.content",
            params![chat_id, key, content],
        );
    }

    pub fn delete_filter(&self, chat_id: &str, key: &str) {
        let conn = self.conn.lock().unwrap();
        let _ = conn.execute(
            "DELETE FROM filters WHERE group_id = ?1 AND key = ?2",
            params![chat_id, key],
        );
    }

    // --- Targets (for Broadcast) ---

    pub fn load_targets(&self) -> Result<Targets> {
        let conn = self.conn.lock().unwrap();
        let mut t = Targets::default();

        {
            let mut stmt = conn.prepare("SELECT jid FROM wa_groups WHERE jid != ''")?;
            let rows = stmt.query_map([], |row| row.get::<_, String>(0))?;
            for jid in rows.flatten() {
                t.groups.push(jid);
            }
        }
        {
            let mut stmt = conn.prepare("SELECT jid FROM wa_users WHERE jid != ''")?;
            let rows = stmt.query_map([], |row| row.get::<_, String>(0))?;
            for jid in rows.flatten() {
                t.users.push(jid);
            }
        }
        Ok(t)
    }

    // --- Admin Collection Views ---

    pub fn list_users(&self) -> Vec<UserRow> {
        let conn = self.conn.lock().unwrap();
        let Ok(mut stmt) = conn.prepare(
            "SELECT id, jid, lid, push_name, afk, afk_reason FROM wa_users ORDER BY id DESC LIMIT 500",
        ) else {
            return Vec::new();
        };
        stmt.query_map([], |row| {
            Ok(UserRow {
                id: row.get(0)?,
                jid: row.get(1)?,
                lid: row.get(2)?,
                push_name: row.get(3)?,
                afk: row.get::<_, i64>(4)? != 0,
                afk_reason: row.get(5)?,
            })
        })
        .map(|it| it.flatten().collect())
        .unwrap_or_default()
    }

    pub fn list_groups(&self) -> Vec<GroupRow> {
        let conn = self.conn.lock().unwrap();
        let Ok(mut stmt) = conn.prepare(
            "SELECT id, jid, lid, name, welcome, leave, welcome_text, leave_text, anti_revoke FROM wa_groups ORDER BY id DESC LIMIT 500",
        ) else {
            return Vec::new();
        };
        stmt.query_map([], |row| {
            Ok(GroupRow {
                id: row.get(0)?,
                jid: row.get(1)?,
                lid: row.get(2)?,
                name: row.get(3)?,
                welcome: row.get::<_, i64>(4)? != 0,
                leave: row.get::<_, i64>(5)? != 0,
                welcome_text: row.get(6)?,
                leave_text: row.get(7)?,
                anti_revoke: row.get::<_, i64>(8)? != 0,
            })
        })
        .map(|it| it.flatten().collect())
        .unwrap_or_default()
    }

    pub fn list_filters(&self) -> Vec<FilterRow> {
        let conn = self.conn.lock().unwrap();
        let Ok(mut stmt) = conn.prepare(
            "SELECT id, group_id, key, content FROM filters ORDER BY group_id, key LIMIT 500",
        ) else {
            return Vec::new();
        };
        stmt.query_map([], |row| {
            Ok(FilterRow {
                id: row.get(0)?,
                group_id: row.get(1)?,
                key: row.get(2)?,
                content: row.get(3)?,
            })
        })
        .map(|it| it.flatten().collect())
        .unwrap_or_default()
    }

    pub fn list_settings(&self) -> Vec<SettingRow> {
        let conn = self.conn.lock().unwrap();
        let Ok(mut stmt) = conn.prepare(
            "SELECT id, running, broadcast, broadcast_group_only FROM settings ORDER BY id LIMIT 100",
        ) else {
            return Vec::new();
        };
        stmt.query_map([], |row| {
            Ok(SettingRow {
                id: row.get(0)?,
                running: row.get::<_, i64>(1)? != 0,
                broadcast: row.get(2)?,
                broadcast_group_only: row.get::<_, i64>(3)? != 0,
            })
        })
        .map(|it| it.flatten().collect())
        .unwrap_or_default()
    }

    // --- Collection CRUD (Dashboard) ---

    pub fn create_group(&self, row: &GroupRow) -> Result<GroupRow> {
        let conn = self.conn.lock().unwrap();
        conn.execute(
            "INSERT INTO wa_groups (jid, lid, name, welcome, leave, welcome_text, leave_text, anti_revoke)
             VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)",
            params![
                row.jid.trim(),
                row.lid.trim(),
                row.name.trim(),
                if row.welcome { 1 } else { 0 },
                if row.leave { 1 } else { 0 },
                row.welcome_text,
                row.leave_text,
                if row.anti_revoke { 1 } else { 0 },
            ],
        )?;
        let id = conn.last_insert_rowid();
        Ok(GroupRow {
            id,
            jid: row.jid.trim().to_string(),
            lid: row.lid.trim().to_string(),
            name: row.name.trim().to_string(),
            welcome: row.welcome,
            leave: row.leave,
            welcome_text: row.welcome_text.clone(),
            leave_text: row.leave_text.clone(),
            anti_revoke: row.anti_revoke,
        })
    }

    pub fn update_group(&self, id: i64, row: &GroupRow) -> Result<Option<GroupRow>> {
        let conn = self.conn.lock().unwrap();
        let changed = conn.execute(
            "UPDATE wa_groups
             SET jid = ?1, lid = ?2, name = ?3, welcome = ?4, leave = ?5,
                 welcome_text = ?6, leave_text = ?7, anti_revoke = ?8
             WHERE id = ?9",
            params![
                row.jid.trim(),
                row.lid.trim(),
                row.name.trim(),
                if row.welcome { 1 } else { 0 },
                if row.leave { 1 } else { 0 },
                row.welcome_text,
                row.leave_text,
                if row.anti_revoke { 1 } else { 0 },
                id,
            ],
        )?;
        if changed == 0 {
            return Ok(None);
        }
        Ok(Some(GroupRow {
            id,
            jid: row.jid.trim().to_string(),
            lid: row.lid.trim().to_string(),
            name: row.name.trim().to_string(),
            welcome: row.welcome,
            leave: row.leave,
            welcome_text: row.welcome_text.clone(),
            leave_text: row.leave_text.clone(),
            anti_revoke: row.anti_revoke,
        }))
    }

    pub fn delete_group(&self, id: i64) -> Result<bool> {
        let conn = self.conn.lock().unwrap();
        Ok(conn.execute("DELETE FROM wa_groups WHERE id = ?1", params![id])? > 0)
    }

    pub fn create_user(&self, row: &UserRow) -> Result<UserRow> {
        let conn = self.conn.lock().unwrap();
        conn.execute(
            "INSERT INTO wa_users (jid, lid, push_name, afk, afk_reason) VALUES (?1, ?2, ?3, ?4, ?5)",
            params![
                row.jid.trim(),
                row.lid.trim(),
                row.push_name.trim(),
                if row.afk { 1 } else { 0 },
                row.afk_reason,
            ],
        )?;
        let id = conn.last_insert_rowid();
        Ok(UserRow {
            id,
            jid: row.jid.trim().to_string(),
            lid: row.lid.trim().to_string(),
            push_name: row.push_name.trim().to_string(),
            afk: row.afk,
            afk_reason: row.afk_reason.clone(),
        })
    }

    pub fn update_user(&self, id: i64, row: &UserRow) -> Result<Option<UserRow>> {
        let conn = self.conn.lock().unwrap();
        let changed = conn.execute(
            "UPDATE wa_users SET jid = ?1, lid = ?2, push_name = ?3, afk = ?4, afk_reason = ?5 WHERE id = ?6",
            params![
                row.jid.trim(),
                row.lid.trim(),
                row.push_name.trim(),
                if row.afk { 1 } else { 0 },
                row.afk_reason,
                id,
            ],
        )?;
        if changed == 0 {
            return Ok(None);
        }
        Ok(Some(UserRow {
            id,
            jid: row.jid.trim().to_string(),
            lid: row.lid.trim().to_string(),
            push_name: row.push_name.trim().to_string(),
            afk: row.afk,
            afk_reason: row.afk_reason.clone(),
        }))
    }

    pub fn delete_user(&self, id: i64) -> Result<bool> {
        let conn = self.conn.lock().unwrap();
        Ok(conn.execute("DELETE FROM wa_users WHERE id = ?1", params![id])? > 0)
    }

    pub fn create_filter(&self, row: &FilterRow) -> Result<FilterRow> {
        let conn = self.conn.lock().unwrap();
        let group_id = row.group_id.trim();
        let key = row.key.trim().to_lowercase();
        conn.execute(
            "INSERT INTO filters (group_id, key, content) VALUES (?1, ?2, ?3)",
            params![group_id, key, row.content],
        )?;
        let id = conn.last_insert_rowid();
        Ok(FilterRow {
            id,
            group_id: group_id.to_string(),
            key,
            content: row.content.clone(),
        })
    }

    pub fn update_filter(&self, id: i64, row: &FilterRow) -> Result<Option<FilterRow>> {
        let conn = self.conn.lock().unwrap();
        let group_id = row.group_id.trim();
        let key = row.key.trim().to_lowercase();
        let changed = conn.execute(
            "UPDATE filters SET group_id = ?1, key = ?2, content = ?3 WHERE id = ?4",
            params![group_id, key, row.content, id],
        )?;
        if changed == 0 {
            return Ok(None);
        }
        Ok(Some(FilterRow {
            id,
            group_id: group_id.to_string(),
            key,
            content: row.content.clone(),
        }))
    }

    pub fn delete_filter_by_id(&self, id: i64) -> Result<bool> {
        let conn = self.conn.lock().unwrap();
        Ok(conn.execute("DELETE FROM filters WHERE id = ?1", params![id])? > 0)
    }

    pub fn upsert_setting(&self, row: &SettingRow) -> Result<SettingRow> {
        let conn = self.conn.lock().unwrap();
        let id = row.id.trim();
        conn.execute(
            "INSERT INTO settings (id, running, broadcast, broadcast_group_only)
             VALUES (?1, ?2, ?3, ?4)
             ON CONFLICT(id) DO UPDATE SET
                running = excluded.running,
                broadcast = excluded.broadcast,
                broadcast_group_only = excluded.broadcast_group_only",
            params![
                id,
                if row.running { 1 } else { 0 },
                row.broadcast,
                if row.broadcast_group_only { 1 } else { 0 },
            ],
        )?;
        Ok(SettingRow {
            id: id.to_string(),
            running: row.running,
            broadcast: row.broadcast.clone(),
            broadcast_group_only: row.broadcast_group_only,
        })
    }

    pub fn delete_setting(&self, id: &str) -> Result<bool> {
        let conn = self.conn.lock().unwrap();
        Ok(conn.execute("DELETE FROM settings WHERE id = ?1", params![id.trim()])? > 0)
    }

    // --- Anti-revoke Message Cache ---

    pub fn put_cached_message(&self, chat_jid: &str, msg_id: &str, payload: &[u8], stored_at_ms: i64) {
        let conn = self.conn.lock().unwrap();
        let _ = conn.execute(
            "INSERT INTO msg_cache (chat_jid, msg_id, payload, stored_at_ms) VALUES (?1, ?2, ?3, ?4)
             ON CONFLICT(chat_jid, msg_id) DO UPDATE SET payload = excluded.payload, stored_at_ms = excluded.stored_at_ms",
            params![chat_jid, msg_id, payload, stored_at_ms],
        );
    }

    pub fn get_cached_message(&self, chat_jid: &str, msg_id: &str) -> Option<(Vec<u8>, i64)> {
        let conn = self.conn.lock().unwrap();
        conn.query_row(
            "SELECT payload, stored_at_ms FROM msg_cache WHERE chat_jid = ?1 AND msg_id = ?2",
            params![chat_jid, msg_id],
            |row| Ok((row.get(0)?, row.get(1)?)),
        )
        .optional()
        .ok()
        .flatten()
    }

    pub fn delete_cached_message(&self, chat_jid: &str, msg_id: &str) {
        let conn = self.conn.lock().unwrap();
        let _ = conn.execute(
            "DELETE FROM msg_cache WHERE chat_jid = ?1 AND msg_id = ?2",
            params![chat_jid, msg_id],
        );
    }

    pub fn prune_cached_messages(&self, older_than_ms: i64) {
        let conn = self.conn.lock().unwrap();
        let _ = conn.execute(
            "DELETE FROM msg_cache WHERE stored_at_ms < ?1",
            params![older_than_ms],
        );
    }
}

fn hash_password(email: &str, password: &str) -> String {
    use base64::Engine;
    use sha2::{Digest, Sha256};
    let mut hasher = Sha256::new();
    hasher.update(b"neo-rust-admin-v1:");
    hasher.update(email.as_bytes());
    hasher.update(b":");
    hasher.update(password.as_bytes());
    base64::engine::general_purpose::STANDARD.encode(hasher.finalize())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_afk_and_tracking() {
        let db = Database::open_in_memory().unwrap();
        db.track_user("628123@s.whatsapp.net", "111@lid", "Alice");
        assert_eq!(db.lookup_user_push_name("628123@s.whatsapp.net", ""), "Alice");
        db.set_afk("628123@s.whatsapp.net", "111@lid", "Alice", true, "makan");
        let state = db.load_afk("628123@s.whatsapp.net", "");
        assert!(state.enabled);
        assert_eq!(state.reason, "makan");

        let (any_state, name) = db.load_afk_any("111@lid");
        assert!(any_state.enabled);
        assert_eq!(name, "Alice");

        db.set_afk("628123@s.whatsapp.net", "111@lid", "Alice", false, "");
        assert!(!db.load_afk("628123@s.whatsapp.net", "").enabled);
    }

    #[test]
    fn test_filters_and_greetings() {
        let db = Database::open_in_memory().unwrap();
        db.save_filter("123@g.us", "rules", "Baca pin");
        let loaded = db.load_filters();
        assert_eq!(loaded["123@g.us"]["rules"], "Baca pin");
        db.delete_filter("123@g.us", "rules");
        assert!(db.load_filters().is_empty());

        db.set_greeting_enabled("123@g.us", Some(true), None);
        let g = db.load_greeting("123@g.us");
        assert!(g.welcome);
        assert!(!g.leave);
        db.set_greeting_text("123@g.us", "welcome_text", "Halo %number%");
        assert_eq!(db.load_greeting("123@g.us").welcome_text, "Halo %number%");

        assert!(!db.anti_revoke_enabled("123@g.us"));
        db.set_anti_revoke("123@g.us", true);
        assert!(db.anti_revoke_enabled("123@g.us"));
    }

    #[test]
    fn test_targets_and_settings() {
        let db = Database::open_in_memory().unwrap();
        assert!(!db.load_running());
        db.save_running(true);
        assert!(db.load_running());

        db.track_group("111@g.us", "", "Grup A");
        db.track_user("628111@s.whatsapp.net", "", "User A");
        db.track_user("", "onlylid@lid", "LID Only");
        let t = db.load_targets().unwrap();
        assert_eq!(t.groups, vec!["111@g.us"]);
        assert_eq!(t.users, vec!["628111@s.whatsapp.net"]);
    }

    #[test]
    fn test_collection_crud() {
        let db = Database::open_in_memory().unwrap();

        let g = db.create_group(&GroupRow {
            id: 0,
            jid: "123@g.us".into(),
            lid: "".into(),
            name: "Test Group".into(),
            welcome: true,
            leave: false,
            welcome_text: "hi".into(),
            leave_text: "".into(),
            anti_revoke: true,
        }).unwrap();
        assert_eq!(db.list_groups().len(), 1);
        let updated = db.update_group(g.id, &GroupRow { name: "Renamed".into(), ..g.clone() }).unwrap().unwrap();
        assert_eq!(updated.name, "Renamed");
        assert!(db.delete_group(g.id).unwrap());
        assert!(db.list_groups().is_empty());

        let u = db.create_user(&UserRow {
            id: 0,
            jid: "6281@s.whatsapp.net".into(),
            lid: "".into(),
            push_name: "Bob".into(),
            afk: false,
            afk_reason: "".into(),
        }).unwrap();
        assert_eq!(db.list_users().len(), 1);
        let updated_u = db.update_user(u.id, &UserRow { afk: true, afk_reason: "tidur".into(), ..u.clone() }).unwrap().unwrap();
        assert!(updated_u.afk);
        assert!(db.delete_user(u.id).unwrap());
        assert!(db.list_users().is_empty());

        let f = db.create_filter(&FilterRow {
            id: 0,
            group_id: "123@g.us".into(),
            key: "Rules".into(),
            content: "Be nice".into(),
        }).unwrap();
        assert_eq!(f.key, "rules");
        assert!(db.delete_filter_by_id(f.id).unwrap());
        assert!(db.list_filters().is_empty());

        let st = db.upsert_setting(&SettingRow {
            id: "main".into(),
            running: true,
            broadcast: "hello".into(),
            broadcast_group_only: true,
        }).unwrap();
        assert_eq!(st.id, "main");
        assert_eq!(db.list_settings().len(), 1);
        assert!(db.delete_setting("main").unwrap());
    }
}
