use std::collections::HashMap;
use std::sync::{Arc, Mutex, OnceLock};
use std::time::{Duration, Instant};

use anyhow::{Context, Result, bail};
use reqwest::Client as HttpClient;
use serde::Deserialize;
use whatsapp_rust::waproto::whatsapp::Message;

pub const MAX_DOWNLOAD_BYTES: usize = 256 * 1024 * 1024;
pub const SESSION_TTL: Duration = Duration::from_secs(10 * 60);

const BROWSER_UA: &str = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36 Edg/158.0.0.0";

#[derive(Clone)]
pub struct MonoClient {
    pub base_url: String,
    pub api_key: String,
    http: HttpClient,
}

static DEFAULT_CLIENT: OnceLock<MonoClient> = OnceLock::new();

impl MonoClient {
    pub fn default_client() -> &'static Self {
        DEFAULT_CLIENT.get_or_init(|| {
            let base = std::env::var("MONO_BASEURL")
                .ok()
                .filter(|s| !s.trim().is_empty())
                .unwrap_or_else(|| "https://mono.fdvky.me/api/v1".to_string());
            let api_key = std::env::var("MONO_API_KEY").unwrap_or_default();
            let http = HttpClient::builder()
                .timeout(Duration::from_secs(120))
                .build()
                .expect("failed to build reqwest client");
            Self {
                base_url: base.trim_end_matches('/').to_string(),
                api_key,
                http,
            }
        })
    }

    pub async fn get_json<T: for<'de> Deserialize<'de>>(
        &self,
        path: &str,
        params: &[(&str, &str)],
    ) -> Result<T> {
        let mut url = url::Url::parse(&format!("{}{}", self.base_url, path))
            .context("api url")?;
        {
            let mut pairs = url.query_pairs_mut();
            for (k, v) in params {
                pairs.append_pair(k, v);
            }
        }
        let mut req = self.http.get(url);
        if !self.api_key.is_empty() {
            req = req.header("X-API-Key", &self.api_key);
        }
        let resp = req.send().await.context("api request")?;
        let status = resp.status();
        if !status.is_success() {
            let body = resp.bytes().await.unwrap_or_default();
            let snippet = &body[..body.len().min(4096)];
            return Err(api_error(status.as_u16(), snippet));
        }
        resp.json::<T>().await.context("decode api response")
    }

    pub async fn yt_query(&self, raw_url: &str) -> Result<YtDownloadResult> {
        self.get_json("/yt/query", &[("url", raw_url)]).await
    }

    pub async fn yt_search(&self, query: &str) -> Result<Vec<YtSearchResult>> {
        self.get_json("/yt/search", &[("q", query)]).await
    }

    pub async fn playlist_page(&self, raw_url: &str, page: usize) -> Result<YtPlaylistResult> {
        let page_str = page.to_string();
        self.get_json("/yt/playlist", &[("url", raw_url), ("page", &page_str)])
            .await
    }
}

fn api_error(status: u16, body: &[u8]) -> anyhow::Error {
    #[derive(Deserialize)]
    struct ErrBody {
        error: Option<String>,
    }
    if let Ok(parsed) = serde_json::from_slice::<ErrBody>(body) {
        if let Some(msg) = parsed.error.filter(|s| !s.is_empty()) {
            return anyhow::anyhow!("{}", msg);
        }
    }
    anyhow::anyhow!(
        "api {}: {}",
        status,
        String::from_utf8_lossy(body).trim()
    )
}

fn resolve_mime(header: Option<&str>, data: &[u8]) -> String {
    if let Some(h) = header {
        let cleaned = h.split(';').next().unwrap_or(h).trim();
        if !cleaned.is_empty() && cleaned != "application/octet-stream" {
            return cleaned.to_string();
        }
    }
    infer::get(data)
        .map(|t| t.mime_type().to_string())
        .unwrap_or_else(|| "application/octet-stream".to_string())
}

/// Downloads raw bytes and resolved MIME type from a URL, using 1 MB range chunks
/// for googlevideo.com to avoid CDN throttling.
pub async fn download_url(raw_url: &str) -> Result<(Vec<u8>, String)> {
    let http = &MonoClient::default_client().http;
    if raw_url.contains("googlevideo.com") {
        return download_chunked(http, raw_url).await;
    }

    let resp = http
        .get(raw_url)
        .header("User-Agent", BROWSER_UA)
        .header("DNT", "1")
        .header("Upgrade-Insecure-Requests", "1")
        .send()
        .await
        .context("download")?;

    let status = resp.status();
    if !status.is_success() {
        let body = resp.bytes().await.unwrap_or_default();
        let snippet = &body[..body.len().min(4096)];
        return Err(api_error(status.as_u16(), snippet));
    }
    if let Some(len) = resp.content_length() {
        if len as usize > MAX_DOWNLOAD_BYTES {
            bail!("download too large: {} bytes", len);
        }
    }
    let header_mime = resp
        .headers()
        .get(reqwest::header::CONTENT_TYPE)
        .and_then(|v| v.to_str().ok())
        .map(String::from);

    let data = resp.bytes().await.context("read download")?.to_vec();
    if data.len() > MAX_DOWNLOAD_BYTES {
        bail!("download too large: over {} bytes", MAX_DOWNLOAD_BYTES);
    }
    let mime = resolve_mime(header_mime.as_deref(), &data);
    Ok((data, mime))
}

async fn download_chunked(http: &HttpClient, raw_url: &str) -> Result<(Vec<u8>, String)> {
    const CHUNK_SIZE: usize = 1024 * 1024;
    let mut offset = 0usize;
    let mut buf = Vec::new();
    let mut header_mime: Option<String> = None;

    loop {
        let range = format!("bytes={}-{}", offset, offset + CHUNK_SIZE - 1);
        let resp = http
            .get(raw_url)
            .header("User-Agent", BROWSER_UA)
            .header("DNT", "1")
            .header("Upgrade-Insecure-Requests", "1")
            .header("Range", range)
            .send()
            .await
            .context("chunked download")?;

        let status = resp.status().as_u16();
        if status == 416 && offset > 0 {
            break;
        }
        if status != 200 && status != 206 {
            bail!("bad status: {}", status);
        }
        if offset == 0 {
            header_mime = resp
                .headers()
                .get(reqwest::header::CONTENT_TYPE)
                .and_then(|v| v.to_str().ok())
                .map(String::from);
        }

        let chunk = resp.bytes().await.context("read chunk")?;
        if buf.len() + chunk.len() > MAX_DOWNLOAD_BYTES {
            bail!("download too large: over {} bytes", MAX_DOWNLOAD_BYTES);
        }
        buf.extend_from_slice(&chunk);

        if chunk.len() < CHUNK_SIZE || status == 200 {
            break;
        }
        offset += chunk.len();
    }

    let mime = resolve_mime(header_mime.as_deref(), &buf);
    Ok((buf, mime))
}

// --- DTOs ---

#[derive(Debug, Clone, Default, Deserialize)]
pub struct YtFormat {
    #[serde(default)]
    pub ext: String,
    #[serde(default)]
    pub filesize: i64,
    #[serde(rename = "formatId", default)]
    pub format_id: String,
    #[serde(rename = "hasAudio", default)]
    pub has_audio: bool,
    #[serde(default)]
    pub resolution: String,
    #[serde(default)]
    pub url: String,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[allow(dead_code)]
pub struct YtDownloadResult {
    #[serde(rename = "audioFormats", default)]
    pub audio_formats: Vec<YtFormat>,
    #[serde(default)]
    pub thumbnail: String,
    #[serde(default)]
    pub title: String,
    #[serde(rename = "videoFormats", default)]
    pub video_formats: Vec<YtFormat>,
    #[serde(rename = "videoId", default)]
    pub video_id: String,
}

impl YtDownloadResult {
    pub fn find(&self, format_id: &str) -> Option<&YtFormat> {
        self.video_formats
            .iter()
            .find(|f| f.format_id == format_id && !f.url.is_empty())
    }

    pub fn has_format_id(&self, format_id: &str) -> bool {
        self.find(format_id).is_some()
    }

    pub fn best_video(&self) -> Option<&YtFormat> {
        best_format(&self.video_formats, |_| true)
    }

    pub fn best_playable_audio(&self) -> Option<&YtFormat> {
        best_format(&self.audio_formats, |f| {
            matches!(
                f.ext.trim_start_matches('.').to_ascii_lowercase().as_str(),
                "m4a" | "mp3"
            )
        })
    }
}

fn best_format<'a>(
    formats: &'a [YtFormat],
    keep: impl Fn(&YtFormat) -> bool,
) -> Option<&'a YtFormat> {
    let mut best: Option<&YtFormat> = None;
    for f in formats {
        if f.url.is_empty() || !keep(f) {
            continue;
        }
        if best.is_none_or(|b| f.filesize >= b.filesize) {
            best = Some(f);
        }
    }
    best
}

#[derive(Debug, Clone, Default, Deserialize)]
#[allow(dead_code)]
pub struct YtSearchResult {
    #[serde(default)]
    pub ago: String,
    #[serde(default)]
    pub author: String,
    #[serde(rename = "thumbnailUrl", default)]
    pub thumbnail_url: String,
    #[serde(default)]
    pub title: String,
    #[serde(default)]
    pub url: String,
    #[serde(rename = "videoId", default)]
    pub video_id: String,
    #[serde(default)]
    pub views: String,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[allow(dead_code)]
pub struct YtPlaylistVideo {
    #[serde(default)]
    pub author: String,
    #[serde(default)]
    pub duration: i64,
    #[serde(rename = "durationText", default)]
    pub duration_text: String,
    #[serde(default)]
    pub index: i64,
    #[serde(default)]
    pub thumbnail: String,
    #[serde(default)]
    pub title: String,
    #[serde(default)]
    pub url: String,
    #[serde(rename = "videoId", default)]
    pub video_id: String,
    #[serde(default)]
    pub views: i64,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[allow(dead_code)]
pub struct YtPlaylistResult {
    #[serde(default)]
    pub author: String,
    #[serde(rename = "hasNextPage", default)]
    pub has_next_page: bool,
    #[serde(rename = "hasPrevPage", default)]
    pub has_prev_page: bool,
    #[serde(default)]
    pub page: usize,
    #[serde(rename = "pageSize", default)]
    pub page_size: usize,
    #[serde(rename = "playlistId", default)]
    pub playlist_id: String,
    #[serde(default)]
    pub thumbnail: String,
    #[serde(default)]
    pub title: String,
    #[serde(rename = "totalPages", default)]
    pub total_pages: usize,
    #[serde(rename = "totalVideos", default)]
    pub total_videos: usize,
    #[serde(default)]
    pub videos: Vec<YtPlaylistVideo>,
}

impl YtPlaylistResult {
    pub fn downloadable_videos(&self) -> Vec<YtPlaylistVideo> {
        self.videos
            .iter()
            .filter(|v| !v.url.is_empty())
            .cloned()
            .collect()
    }
}

// --- Per-sender TTL session store ---

struct SessionEntry<T> {
    value: T,
    expires_at: Instant,
}

pub struct SessionStore<T> {
    entries: Mutex<HashMap<String, SessionEntry<T>>>,
    last_sweep: Mutex<Instant>,
}

impl<T: Clone> SessionStore<T> {
    pub fn new() -> Self {
        Self {
            entries: Mutex::new(HashMap::new()),
            last_sweep: Mutex::new(Instant::now()),
        }
    }

    fn key(chat_id: &str, sender_id: &str) -> String {
        format!("{chat_id}|{sender_id}")
    }

    pub fn set(&self, chat_id: &str, sender_id: &str, value: T) {
        let now = Instant::now();
        {
            let mut last = self.last_sweep.lock().unwrap();
            if now.duration_since(*last) >= Duration::from_secs(60) {
                *last = now;
                let mut map = self.entries.lock().unwrap();
                map.retain(|_, e| now <= e.expires_at);
            }
        }
        let mut map = self.entries.lock().unwrap();
        map.insert(
            Self::key(chat_id, sender_id),
            SessionEntry {
                value,
                expires_at: now + SESSION_TTL,
            },
        );
    }

    pub fn get(&self, chat_id: &str, sender_id: &str) -> Option<T> {
        let key = Self::key(chat_id, sender_id);
        let mut map = self.entries.lock().unwrap();
        if let Some(entry) = map.get(&key) {
            if Instant::now() > entry.expires_at {
                map.remove(&key);
                return None;
            }
            return Some(entry.value.clone());
        }
        None
    }

    pub fn clear(&self, chat_id: &str, sender_id: &str) {
        self.entries
            .lock()
            .unwrap()
            .remove(&Self::key(chat_id, sender_id));
    }

    pub fn delete_where(&self, chat_id: &str, sender_id: &str, pred: impl Fn(&T) -> bool) -> bool {
        let key = Self::key(chat_id, sender_id);
        let mut map = self.entries.lock().unwrap();
        if map.get(&key).is_some_and(|e| pred(&e.value)) {
            map.remove(&key);
            return true;
        }
        false
    }

    pub fn expire_where(&self, chat_id: &str, sender_id: &str, pred: impl Fn(&T) -> bool) -> bool {
        let key = Self::key(chat_id, sender_id);
        let mut map = self.entries.lock().unwrap();
        if map
            .get(&key)
            .is_some_and(|e| Instant::now() >= e.expires_at && pred(&e.value))
        {
            map.remove(&key);
            return true;
        }
        false
    }

    pub fn take_where(&self, chat_id: &str, sender_id: &str, pred: impl Fn(&T) -> bool) -> Option<T> {
        let key = Self::key(chat_id, sender_id);
        let mut map = self.entries.lock().unwrap();
        if let Some(entry) = map.get(&key) {
            if Instant::now() > entry.expires_at {
                map.remove(&key);
                return None;
            }
            if pred(&entry.value) {
                return map.remove(&key).map(|e| e.value);
            }
        }
        None
    }
}

#[derive(Clone)]
pub struct FormatSession {
    pub id: u64,
    pub result: Arc<YtDownloadResult>,
    pub message_id: String,
    pub message: Message,
    pub document_only: bool,
}

#[derive(Clone)]
pub struct SearchSession {
    pub results: Vec<YtSearchResult>,
    pub document_only: bool,
    pub message_id: String,
}

#[derive(Clone)]
pub struct PlaylistSession {
    pub url: String,
    pub page: usize,
    pub result: Arc<YtPlaylistResult>,
    pub document_only: bool,
    pub message_id: String,
}

pub struct PickerSessions {
    pub formats: SessionStore<FormatSession>,
    pub searches: SessionStore<SearchSession>,
    pub playlists: SessionStore<PlaylistSession>,
}

impl PickerSessions {
    pub fn new() -> Self {
        Self {
            formats: SessionStore::new(),
            searches: SessionStore::new(),
            playlists: SessionStore::new(),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_yt_format_selection() {
        let res = YtDownloadResult {
            title: "Test".into(),
            video_id: "abc12345678".into(),
            video_formats: vec![
                YtFormat {
                    format_id: "18".into(),
                    ext: "mp4".into(),
                    filesize: 100,
                    url: "https://example.com/18".into(),
                    ..Default::default()
                },
                YtFormat {
                    format_id: "22".into(),
                    ext: "mp4".into(),
                    filesize: 500,
                    url: "https://example.com/22".into(),
                    ..Default::default()
                },
            ],
            audio_formats: vec![
                YtFormat {
                    format_id: "251".into(),
                    ext: "webm".into(),
                    filesize: 999,
                    url: "https://example.com/251".into(),
                    ..Default::default()
                },
                YtFormat {
                    format_id: "140".into(),
                    ext: "m4a".into(),
                    filesize: 200,
                    url: "https://example.com/140".into(),
                    ..Default::default()
                },
            ],
            ..Default::default()
        };

        assert_eq!(res.best_video().unwrap().format_id, "22");
        assert_eq!(res.best_playable_audio().unwrap().format_id, "140");
        assert!(res.has_format_id("18"));
        assert!(!res.has_format_id("999"));
    }
}
