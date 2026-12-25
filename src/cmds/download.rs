use std::sync::{Arc, OnceLock};
use std::time::Duration;

use regex::Regex;
use serde::Deserialize;

use crate::api::{
    MonoClient, PlaylistSession, SESSION_TTL, SearchSession, YtDownloadResult, YtFormat,
    YtPlaylistResult, YtPlaylistVideo, YtSearchResult,
};
use crate::context::{Ctx, get_quoted_message, get_quoted_stanza_id, message_text};
use crate::core::{Command, Handler};
use crate::helper;

fn link_regex() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"(?i)https?://[^\s]+").unwrap())
}

fn yt_regex() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(r#"(?i)(?:youtube\.com/(?:[^/]+/.+/|(?:v|e(?:mbed)?)/|.*[?&]v=)|youtu\.be/|youtube\.com/shorts/)([^"&?/\s]{11})"#).unwrap()
    })
}

fn playlist_regex() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"(?i)(?:youtube\.com|youtu\.be)/.*[?&]list=([a-zA-Z0-9_-]+)").unwrap())
}

fn single_video_regex() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"(?i)(?:[?&]v=|youtu\.be/)[a-zA-Z0-9_-]{11}").unwrap())
}

fn fb_regex() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(r"(?i)(?:facebook\.com|fb\.com|fb\.watch)/(?:share/[pr]/|reel/|watch/?\?v=|.*/videos/)?([a-zA-Z0-9_\-]+)").unwrap()
    })
}

fn tt_regex() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"(?i)^https?://(?:[\w-]+\.)?tiktok\.com(?:/.*)?$").unwrap())
}

fn ig_regex() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(r"(?i)(?:instagram\.com|instagr\.am)/(?:p|reel|tv|share)/([a-zA-Z0-9_\-]+)")
            .unwrap()
    })
}

pub fn is_playlist_url(url: &str) -> bool {
    playlist_regex().is_match(url) && !single_video_regex().is_match(url)
}

pub fn detect_download_source(url: &str) -> Option<&'static str> {
    if is_playlist_url(url) || yt_regex().is_match(url) {
        Some("youtube")
    } else if fb_regex().is_match(url) {
        Some("facebook")
    } else if tt_regex().is_match(url) {
        Some("tiktok")
    } else if ig_regex().is_match(url) {
        Some("instagram")
    } else {
        None
    }
}

pub fn register(handler: &Handler) {
    handler.register(Command {
        name: "download",
        aliases: &["dl", "unduh", "mp3", "mp4"],
        category: "download",
        description: "Mengunduh video atau audio dari YouTube, Facebook, TikTok, dan Instagram",
        usage: "download <link>",
        example: "dl https://youtu.be/dQw4w9WgXcQ",
        guide: "Alias *mp3* mengunduh audio (YouTube memakai ytmp3, media lain dikonversi ke mp3 bila bisa), *mp4* mengunduh video terbaik.\nKirim kata kunci (bukan link) untuk mencari di YouTube, atau balas pesan berisi link dengan perintah ini untuk mengunduhnya.\nTambahkan *--doc* atau *-d* untuk mengirim hasilnya sebagai dokumen.",
        hidden: false,
        permissions: &[],
        run: Arc::new(|ctx| Box::pin(run_download(ctx))),
    });

    handler.register(Command {
        name: "youtube",
        aliases: &["yt", "ytdl", "ytmp3", "ytmp4"],
        category: "download",
        description: "Mengunduh video atau audio YouTube",
        usage: "yt <link youtube>",
        example: "yt https://youtu.be/dQw4w9WgXcQ",
        guide: "Link video biasa menampilkan daftar format untuk dipilih. Balas *audio* atau *mp3* untuk langsung mengambil audio terbaik, atau balas kode format dari daftar.\nKirim kata kunci (bukan link) untuk mencari di YouTube.\nAlias *ytmp3* langsung mengunduh audio m4a terbaik, *ytmp4* video terbaik.\nTambahkan *--doc* atau *-d* untuk mengirim hasilnya sebagai dokumen.\nLink *playlist* menampilkan 10 video per halaman; balas *next*/*prev* untuk berpindah halaman dan *mp3*/*mp4* untuk mengunduh seluruh halaman.",
        hidden: true,
        permissions: &[],
        run: Arc::new(|ctx| Box::pin(run_youtube_cmd(ctx))),
    });

    handler.register(Command {
        name: "ytsearch",
        aliases: &["yts", "youtubesearch"],
        category: "download",
        description: "Mencari video YouTube lalu mengunduhnya",
        usage: "ytsearch <kata kunci>",
        example: "ytsearch lofi hip hop",
        guide: "Bot menampilkan daftar hasil pencarian. Balas nomor hasil untuk membuka pilihan format unduhan, atau *cancel* untuk berhenti.\nTambahkan *--doc* atau *-d* untuk mengirim hasilnya sebagai dokumen.",
        hidden: true,
        permissions: &[],
        run: Arc::new(|ctx| Box::pin(run_youtube_search(ctx))),
    });

    handler.register(Command {
        name: "playlist",
        aliases: &["ytplaylist", "yta", "playlistdl"],
        category: "download",
        description: "Mengunduh video dari playlist YouTube per halaman",
        usage: "playlist <link playlist>",
        example: "playlist https://www.youtube.com/playlist?list=PLxxxxxxxx",
        guide: "Bot menampilkan 10 video pertama. Balas *next* untuk halaman berikutnya atau *prev* untuk kembali.\nBalas *mp3* untuk mengunduh audio halaman ini sebagai dokumen, atau *mp4* untuk mengunduh videonya. *cancel* menghentikan pemilihan.\nTambahkan *--doc* atau *-d* agar hasil *mp4* juga dikirim sebagai dokumen.",
        hidden: true,
        permissions: &[],
        run: Arc::new(|ctx| Box::pin(run_playlist_cmd(ctx))),
    });

    handler.register(Command {
        name: "facebook",
        aliases: &["fb"],
        category: "download",
        description: "Mengunduh video atau audio Facebook",
        usage: "fb <link facebook>",
        example: "fb https://www.facebook.com/reel/10153231379946729",
        guide: "",
        hidden: true,
        permissions: &[],
        run: Arc::new(|ctx| Box::pin(run_facebook(ctx))),
    });

    handler.register(Command {
        name: "instagram",
        aliases: &["ig"],
        category: "download",
        description: "Mengunduh foto atau video Instagram",
        usage: "ig <link instagram>",
        example: "ig https://www.instagram.com/p/CbBjBXhPYx-/",
        guide: "",
        hidden: true,
        permissions: &[],
        run: Arc::new(|ctx| Box::pin(run_instagram(ctx))),
    });

    handler.register(Command {
        name: "tiktok",
        aliases: &["tt", "tk"],
        category: "download",
        description: "Mengunduh video atau foto TikTok tanpa watermark",
        usage: "tiktok <link tiktok>",
        example: "tiktok https://www.tiktok.com/@username/video/1234567890",
        guide: "",
        hidden: true,
        permissions: &[],
        run: Arc::new(|ctx| Box::pin(run_tiktok(ctx))),
    });

    handler.use_middleware(Arc::new(|ctx| Box::pin(doc_flag_middleware(ctx))));
    handler.use_middleware(Arc::new(|ctx| Box::pin(quoted_link_middleware(ctx))));
    handler.use_middleware(Arc::new(|ctx| Box::pin(yt_reply_middleware(ctx))));
    handler.use_middleware(Arc::new(|ctx| Box::pin(yt_search_middleware(ctx))));
    handler.use_middleware(Arc::new(|ctx| Box::pin(playlist_middleware(ctx))));
}

async fn doc_flag_middleware(ctx: &mut Ctx) -> bool {
    if ctx
        .handler
        .get(&ctx.cmd)
        .is_some_and(|c| c.category == "download")
    {
        let mut rest = Vec::with_capacity(ctx.arguments.len());
        let mut doc = false;
        for arg in &ctx.arguments {
            match arg.to_lowercase().as_str() {
                "--doc" | "--document" | "-d" => doc = true,
                _ => rest.push(arg.clone()),
            }
        }
        ctx.document_only = ctx.document_only || doc;
        ctx.arguments = rest;
    }
    false
}

async fn quoted_link_middleware(ctx: &mut Ctx) -> bool {
    let is_dl = ctx
        .handler
        .get(&ctx.cmd)
        .is_some_and(|c| c.category == "download" && c.name != "ytsearch");
    if !is_dl || !ctx.arguments.is_empty() {
        return false;
    }
    if let Some(quoted) = get_quoted_message(&ctx.message) {
        let qtext = message_text(quoted);
        if let Some(m) = link_regex().find(qtext) {
            ctx.arguments = vec![m.as_str().to_string()];
        }
    }
    false
}

#[derive(Clone, Copy, PartialEq, Eq)]
enum YtMode {
    Picker,
    Audio,
    Video,
}

async fn run_download(ctx: &mut Ctx) {
    let url = ctx.arg(0).to_string();
    if url.is_empty() {
        ctx.usage("Link belum dikirim.").await;
        return;
    }

    let cmd = ctx.cmd.clone();
    let Some(source) = detect_download_source(&url) else {
        if !ctx.args_from(0).contains("://") {
            run_youtube_search(ctx).await;
            return;
        }
        ctx.usage(&format!("Link tidak dikenali: {url}")).await;
        return;
    };

    if source == "youtube" {
        let mode = match cmd.as_str() {
            "mp3" => YtMode::Audio,
            "mp4" => YtMode::Video,
            _ => YtMode::Picker,
        };
        run_youtube(ctx, &url, mode).await;
        return;
    }

    ctx.audio_only = cmd == "mp3";
    match source {
        "facebook" => run_facebook(ctx).await,
        "tiktok" => run_tiktok(ctx).await,
        "instagram" => run_instagram(ctx).await,
        _ => {}
    }
}

async fn run_youtube_cmd(ctx: &mut Ctx) {
    let url = ctx.arg(0).to_string();
    if !url.is_empty() && !ctx.args_from(0).contains("://") {
        run_youtube_search(ctx).await;
        return;
    }
    let mode = match ctx.cmd.as_str() {
        "ytmp3" => YtMode::Audio,
        "ytmp4" => YtMode::Video,
        _ => YtMode::Picker,
    };
    run_youtube(ctx, &url, mode).await;
}

async fn run_youtube(ctx: &mut Ctx, url: &str, mode: YtMode) {
    if url.is_empty() {
        ctx.usage("Link YouTube belum dikirim.").await;
        return;
    }
    if is_playlist_url(url) {
        show_playlist_page(ctx, url, 1).await;
        return;
    }
    if !yt_regex().is_match(url) {
        ctx.usage(&format!("Link YouTube tidak valid: {url}")).await;
        return;
    }

    ctx.send("🔎 Mengambil daftar format...").await;
    let res = match MonoClient::default_client().yt_query(url).await {
        Ok(r) => r,
        Err(e) => {
            ctx.reply(format!("❌ Gagal membuka video: {e}")).await;
            return;
        }
    };
    if res.video_formats.is_empty() && res.audio_formats.is_empty() {
        ctx.reply("❌ Format video tidak tersedia.").await;
        return;
    }

    match mode {
        YtMode::Audio => {
            let Some(chosen) = res.best_playable_audio() else {
                ctx.reply("❌ Format audio tidak tersedia.").await;
                return;
            };
            if let Err(e) = helper::download_and_send(ctx, &chosen.url, &res.title).await {
                ctx.reply(format!("❌ Gagal mengunduh: {e}")).await;
            }
        }
        YtMode::Video => {
            let Some(chosen) = res.best_video() else {
                ctx.reply("❌ Format video tidak tersedia.").await;
                return;
            };
            if let Err(e) = helper::download_and_send(ctx, &chosen.url, &res.title).await {
                ctx.reply(format!("❌ Gagal mengunduh: {e}")).await;
            }
        }
        YtMode::Picker => {
            helper::send_format_picker(ctx, res).await;
        }
    }
}

async fn yt_reply_middleware(ctx: &mut Ctx) -> bool {
    if !ctx.cmd.is_empty() || get_quoted_stanza_id(&ctx.message).is_none() {
        return false;
    }
    let text = message_text(&ctx.raw_message).trim().to_string();
    if text.is_empty() {
        return false;
    }
    let (chat, sender) = ctx.session_ids();
    if matches!(text.to_lowercase().as_str(), "audio" | "mp3") {
        let Some(session) = ctx
            .sessions
            .formats
            .take_where(&chat, &sender, |s| s.result.best_playable_audio().is_some())
        else {
            return false;
        };
        helper::send_best_audio(ctx, &session).await;
        return true;
    }

    let Some(session) = ctx
        .sessions
        .formats
        .take_where(&chat, &sender, |s| s.result.has_format_id(&text))
    else {
        return false;
    };
    helper::send_selected_format(ctx, &session, &text).await;
    true
}

// --- YouTube Search ---

async fn run_youtube_search(ctx: &mut Ctx) {
    let query = ctx.args_from(0).trim().to_string();
    if query.is_empty() {
        ctx.usage("Kata kunci pencarian belum dikirim.").await;
        return;
    }

    let msg_id = ctx
        .edit_text_or_resend("", "🔎 Mencari di YouTube...")
        .await
        .unwrap_or_default();

    let results = match MonoClient::default_client().yt_search(&query).await {
        Ok(r) => r,
        Err(e) => {
            let _ = ctx
                .edit_text_or_resend(&msg_id, &format!("❌ Gagal mencari: {e}"))
                .await;
            return;
        }
    };
    let results: Vec<YtSearchResult> = results
        .into_iter()
        .filter(|r| yt_regex().is_match(&r.url))
        .collect();
    if results.is_empty() {
        let _ = ctx
            .edit_text_or_resend(&msg_id, &format!("❌ Tidak ada hasil untuk *{query}*."))
            .await;
        return;
    }

    let caption = search_caption(&query, &results);
    let id = ctx
        .edit_text_or_resend(&msg_id, &caption)
        .await
        .unwrap_or_default();
    let (chat, sender) = ctx.session_ids();
    ctx.sessions.searches.set(
        &chat,
        &sender,
        SearchSession {
            results,
            document_only: ctx.document_only,
            message_id: id.clone(),
        },
    );

    let sessions = ctx.sessions.clone();
    let id_clone = id.clone();
    ctx.revoke_after(id, SESSION_TTL, move || {
        sessions
            .searches
            .expire_where(&chat, &sender, |s| s.message_id == id_clone)
    });
}

fn search_caption(query: &str, results: &[YtSearchResult]) -> String {
    let mut out = format!("🔎 *Hasil pencarian: {query}*\n\n");
    for (i, r) in results.iter().enumerate() {
        let title = if r.title.is_empty() {
            "Tanpa judul"
        } else {
            &r.title
        };
        out.push_str(&format!("{}. {title}\n", i + 1));
        let mut meta = Vec::new();
        if !r.author.is_empty() {
            meta.push(format!("👤 {}", r.author));
        }
        if !r.views.is_empty() {
            meta.push(format!("👁 {}", r.views));
        }
        if !r.ago.is_empty() {
            meta.push(format!("🕒 {}", r.ago));
        }
        if !meta.is_empty() {
            out.push_str(&format!("   {}\n", meta.join(" · ")));
        }
    }
    out.push_str("\nBalas nomor untuk memilih video, *cancel* untuk berhenti.");
    out
}

async fn yt_search_middleware(ctx: &mut Ctx) -> bool {
    if !ctx.cmd.is_empty() {
        return false;
    }
    let (chat, sender) = ctx.session_ids();
    let Some(session) = ctx.sessions.searches.get(&chat, &sender) else {
        return false;
    };
    if session.document_only {
        ctx.document_only = true;
    }

    let action = message_text(&ctx.raw_message).trim().to_lowercase();
    if matches!(action.as_str(), "cancel" | "batal" | "no" | "tidak") {
        ctx.sessions.searches.clear(&chat, &sender);
        if !session.message_id.is_empty() {
            let _ = ctx.revoke_message(&session.message_id).await;
        }
        ctx.reply("❌ Pencarian dibatalkan.").await;
        return true;
    }

    let Ok(n) = action.parse::<usize>() else {
        return false;
    };
    if n < 1 || n > session.results.len() {
        return false;
    }
    ctx.sessions.searches.clear(&chat, &sender);
    if !session.message_id.is_empty() {
        let _ = ctx.revoke_message(&session.message_id).await;
    }
    let url = session.results[n - 1].url.clone();
    run_youtube(ctx, &url, YtMode::Picker).await;
    true
}

// --- YouTube Playlist ---

async fn run_playlist_cmd(ctx: &mut Ctx) {
    let url = ctx.arg(0).to_string();
    if url.is_empty() {
        ctx.usage("Link playlist belum dikirim.").await;
        return;
    }
    if !playlist_regex().is_match(&url) {
        ctx.usage(&format!("Link playlist tidak valid: {url}")).await;
        return;
    }
    show_playlist_page(ctx, &url, 1).await;
}

async fn show_playlist_page(ctx: &Ctx, url: &str, page: usize) {
    let (chat, sender) = ctx.session_ids();
    let old_id = ctx
        .sessions
        .playlists
        .get(&chat, &sender)
        .map(|s| s.message_id)
        .unwrap_or_default();
    if old_id.is_empty() {
        ctx.send(format!("🔎 Mengambil playlist halaman {page}..."))
            .await;
    }

    let res = match MonoClient::default_client().playlist_page(url, page).await {
        Ok(r) => r,
        Err(e) => {
            ctx.reply(format!("❌ Gagal membuka playlist: {e}")).await;
            return;
        }
    };
    if res.videos.is_empty() {
        ctx.reply("❌ Tidak ada video di playlist ini.").await;
        return;
    }

    let caption = playlist_caption(&res);
    let id = ctx
        .edit_text_or_resend(&old_id, &caption)
        .await
        .unwrap_or_default();

    ctx.sessions.playlists.set(
        &chat,
        &sender,
        PlaylistSession {
            url: url.to_string(),
            page: res.page,
            result: Arc::new(res),
            document_only: ctx.document_only,
            message_id: id.clone(),
        },
    );

    let sessions = ctx.sessions.clone();
    let id_clone = id.clone();
    ctx.revoke_after(id, SESSION_TTL, move || {
        sessions
            .playlists
            .expire_where(&chat, &sender, |s| s.message_id == id_clone)
    });
}

fn playlist_caption(res: &YtPlaylistResult) -> String {
    let mut out = format!("🎬 *{}*\n", res.title);
    if !res.author.is_empty() {
        out.push_str(&format!("👤 {}\n", res.author));
    }
    out.push_str(&format!(
        "📄 Halaman {}/{} · {} video\n\n",
        res.page, res.total_pages, res.total_videos
    ));
    for (i, v) in res.videos.iter().enumerate() {
        let dur = if !v.duration_text.is_empty() {
            v.duration_text.clone()
        } else if v.duration > 0 {
            format!("{}:{:02}", v.duration / 60, v.duration % 60)
        } else {
            String::new()
        };
        if dur.is_empty() {
            out.push_str(&format!("{}. {}\n", i + 1, v.title));
        } else {
            out.push_str(&format!("{}. {} ({dur})\n", i + 1, v.title));
        }
    }
    out.push_str("\nBalas *next* untuk halaman berikutnya");
    if res.has_prev_page {
        out.push_str(", *prev* untuk sebelumnya");
    }
    out.push_str(".\nBalas *mp3* (audio, dokumen) atau *mp4* (video) untuk mengunduh semua di halaman ini, *cancel* untuk berhenti.");
    out
}

async fn playlist_middleware(ctx: &mut Ctx) -> bool {
    if !ctx.cmd.is_empty() {
        return false;
    }
    let (chat, sender) = ctx.session_ids();
    let Some(session) = ctx.sessions.playlists.get(&chat, &sender) else {
        return false;
    };
    if session.document_only {
        ctx.document_only = true;
    }

    let action = message_text(&ctx.raw_message).trim().to_lowercase();
    match action.as_str() {
        "next" | "prev" | "back" => {
            let page = if action == "next" {
                if !session.result.has_next_page {
                    ctx.reply("📄 Ini halaman terakhir.").await;
                    return true;
                }
                session.page + 1
            } else {
                if session.page <= 1 {
                    ctx.reply("📄 Ini halaman pertama.").await;
                    return true;
                }
                session.page - 1
            };
            show_playlist_page(ctx, &session.url, page).await;
            true
        }
        "mp3" | "audio" | "mp4" | "video" => {
            ctx.sessions.playlists.clear(&chat, &sender);
            let is_mp3 = matches!(action.as_str(), "mp3" | "audio");
            if !session.message_id.is_empty() {
                let label = if is_mp3 { "audio" } else { "video" };
                let count = session.result.downloadable_videos().len();
                let _ = ctx
                    .edit_text_or_resend(
                        &session.message_id,
                        &format!(
                            "📥 Sedang mengunduh {count} {label} dari halaman {}...",
                            session.result.page
                        ),
                    )
                    .await;
            }
            download_playlist_page(ctx, &session.result, is_mp3).await;
            true
        }
        "cancel" | "batal" | "no" | "tidak" => {
            ctx.sessions.playlists.clear(&chat, &sender);
            if !session.message_id.is_empty() {
                let _ = ctx.revoke_message(&session.message_id).await;
            }
            ctx.reply("❌ Pemilihan dibatalkan.").await;
            true
        }
        _ => false,
    }
}

async fn download_playlist_page(ctx: &mut Ctx, res: &YtPlaylistResult, is_mp3: bool) {
    let videos = res.downloadable_videos();
    if videos.is_empty() {
        ctx.reply("❌ Tidak ada video di halaman ini.").await;
        return;
    }
    let label = if is_mp3 {
        ctx.document_only = true;
        "audio"
    } else {
        "video"
    };
    let mut failed = 0usize;
    for (i, video) in videos.iter().enumerate() {
        if let Err(e) = download_playlist_item(ctx, video, is_mp3).await {
            failed += 1;
            ctx.send(format!("❌ Video {} ({}) gagal: {e}", i + 1, video.title))
                .await;
        }
    }
    let mut summary = format!("✅ Selesai: {} {label} terkirim", videos.len() - failed);
    if failed > 0 {
        summary.push_str(&format!(", {failed} gagal"));
    }
    ctx.send(summary).await;
}

async fn download_playlist_item(ctx: &Ctx, video: &YtPlaylistVideo, is_mp3: bool) -> anyhow::Result<()> {
    let query = MonoClient::default_client().yt_query(&video.url).await?;
    let title = if query.title.is_empty() {
        &video.title
    } else {
        &query.title
    };
    tokio::time::sleep(Duration::from_secs(2)).await;
    let chosen = if is_mp3 {
        query
            .best_playable_audio()
            .ok_or_else(|| anyhow::anyhow!("tidak ada format audio"))?
    } else {
        query
            .best_video()
            .ok_or_else(|| anyhow::anyhow!("tidak ada format video"))?
    };
    helper::download_and_send(ctx, &chosen.url, title).await
}

// --- Facebook, Instagram, TikTok ---

fn best_facebook_format(formats: &[YtFormat]) -> Option<&YtFormat> {
    if let Some(best_audio) = formats
        .iter()
        .rev()
        .find(|f| !f.url.is_empty() && f.has_audio)
    {
        return Some(best_audio);
    }
    formats.iter().rev().find(|f| !f.url.is_empty())
}

async fn run_facebook(ctx: &mut Ctx) {
    let url = ctx.arg(0).to_string();
    if url.is_empty() {
        ctx.usage("Link Facebook belum dikirim.").await;
        return;
    }
    if !fb_regex().is_match(&url) {
        ctx.usage(&format!("Link Facebook tidak valid: {url}")).await;
        return;
    }
    ctx.send("🔎 Mengambil video...").await;
    let res: YtDownloadResult = match MonoClient::default_client()
        .get_json("/fb", &[("url", &url)])
        .await
    {
        Ok(r) => r,
        Err(e) => {
            ctx.reply(format!("❌ Gagal mengambil video: {e}")).await;
            return;
        }
    };
    let Some(best) = best_facebook_format(&res.video_formats) else {
        ctx.reply("❌ Video tidak ditemukan. Pastikan postingan bisa diakses publik.")
            .await;
        return;
    };
    if let Err(e) = helper::download_and_send(ctx, &best.url, &res.title).await {
        ctx.reply(format!("❌ Gagal mengunduh video: {e}")).await;
    }
}

#[derive(Deserialize)]
struct InstagramVideo {
    #[serde(default)]
    src: String,
}

#[derive(Deserialize)]
struct InstagramResult {
    #[serde(default)]
    images: Vec<String>,
    #[serde(default)]
    videos: Vec<InstagramVideo>,
}

async fn run_instagram(ctx: &mut Ctx) {
    let url = ctx.arg(0).to_string();
    if url.is_empty() {
        ctx.usage("Link Instagram belum dikirim.").await;
        return;
    }
    if !ig_regex().is_match(&url) {
        ctx.usage(&format!("Link Instagram tidak valid: {url}")).await;
        return;
    }
    ctx.send("🔎 Mengambil media...").await;
    let res: InstagramResult = match MonoClient::default_client()
        .get_json("/ig", &[("url", &url)])
        .await
    {
        Ok(r) => r,
        Err(e) => {
            ctx.reply(format!("❌ Gagal mengambil media: {e}")).await;
            return;
        }
    };
    if res.videos.is_empty() && res.images.is_empty() {
        ctx.reply("❌ Media tidak ditemukan. Pastikan postingannya publik dan bukan Story.")
            .await;
        return;
    }
    for v in &res.videos {
        if let Err(e) = helper::download_and_send(ctx, &v.src, "").await {
            ctx.reply(format!("❌ Gagal mengunduh video: {e}")).await;
            return;
        }
    }
    for img in &res.images {
        if let Err(e) = helper::download_and_send(ctx, img, "").await {
            ctx.reply(format!("❌ Gagal mengunduh foto: {e}")).await;
            return;
        }
    }
}

#[derive(Deserialize)]
struct TikTokResult {
    #[serde(default)]
    description: String,
    #[serde(default)]
    image_url: Vec<String>,
    #[serde(default)]
    username: String,
    #[serde(default)]
    video_url: Vec<String>,
}

async fn run_tiktok(ctx: &mut Ctx) {
    let url = ctx.arg(0).to_string();
    if url.is_empty() {
        ctx.usage("Link TikTok belum dikirim.").await;
        return;
    }
    if !tt_regex().is_match(&url) {
        ctx.usage(&format!("Link TikTok tidak valid: {url}")).await;
        return;
    }
    ctx.send("🔎 Mengambil media...").await;
    let res: TikTokResult = match MonoClient::default_client()
        .get_json("/tiktok", &[("url", &url)])
        .await
    {
        Ok(r) => r,
        Err(e) => {
            ctx.reply(format!("❌ Gagal mengambil media: {e}")).await;
            return;
        }
    };
    let mut caption = format!("@{}", res.username);
    if !res.description.is_empty() {
        caption.push('\n');
        caption.push_str(&res.description);
    }
    if let Some(vid) = res.video_url.first() {
        if let Err(e) = helper::download_and_send(ctx, vid, &caption).await {
            ctx.reply(format!("❌ Gagal mengunduh video: {e}")).await;
        }
    } else if !res.image_url.is_empty() {
        for (i, img) in res.image_url.iter().enumerate() {
            if let Err(e) = helper::download_and_send(ctx, img, &caption).await {
                ctx.reply(format!("❌ Gagal mengunduh foto {}: {e}", i + 1))
                    .await;
                return;
            }
        }
    } else {
        ctx.reply("❌ Tidak ada media di link ini.").await;
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_url_detection() {
        assert_eq!(
            detect_download_source("https://youtu.be/dQw4w9WgXcQ"),
            Some("youtube")
        );
        assert_eq!(
            detect_download_source("https://www.youtube.com/playlist?list=PL12345"),
            Some("youtube")
        );
        assert!(is_playlist_url("https://www.youtube.com/playlist?list=PL12345"));
        assert!(!is_playlist_url(
            "https://www.youtube.com/watch?v=dQw4w9WgXcQ&list=PL12345"
        ));
        assert_eq!(
            detect_download_source("https://www.tiktok.com/@user/video/12345"),
            Some("tiktok")
        );
        assert_eq!(
            detect_download_source("https://www.instagram.com/reel/abc123/"),
            Some("instagram")
        );
        assert_eq!(
            detect_download_source("https://www.facebook.com/reel/123456"),
            Some("facebook")
        );
    }
}
