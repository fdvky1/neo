use std::io::Cursor;
use std::path::Path;
use std::sync::{Arc, OnceLock};
use std::time::Duration;

use ab_glyph::{Font, FontRef, PxScale, ScaleFont};
use anyhow::{Context, Result, bail};
use base64::Engine;
use image::imageops::FilterType;
use image::{DynamicImage, Rgba};
use serde::{Deserialize, Serialize};
use whatsapp_rust::waproto::whatsapp as wa;
use whatsapp_rust::{ProfilePictureLookup, ProfilePictureRequest, ProfilePictureTarget, ProfilePictureType};

use crate::context::{Ctx, get_context_info, get_quoted_message, message_text, parse_jid};
use crate::core::{Command, Handler};
use crate::greeting::render::{BOLD_FONT_BYTES, draw_text_line, measure_text};
use crate::helper::{exif, media_convert};

pub fn register(handler: &Handler) {
    handler.register(Command {
        name: "sticker",
        aliases: &["s", "stiker", "sa"],
        category: "media",
        description: "Membuat stiker dari foto/video atau menambahkan suara ke stiker",
        usage: "sticker [nama pack|penerbit] [-a]",
        example: "sticker My Pack|Nama Saya -a · lalu balas videonya",
        guide: "*Cara pakai:*\n• Kirim foto/video dengan caption perintah ini, atau balas fotonya.\n• Video jadi stiker bergerak, maksimal 15 detik.\n• Tambah *-a* untuk mengambil suara dari video yang dikirim/dibalas.\n• Balas stiker lama dengan audio/voice note untuk menimpanya dengan suara baru.\n• Alias *sa* otomatis memakai *-a*; tanpa video, ia membuat stiker kutipan.\n\n*Nama pack:* tambahkan \"nama pack|penerbit\" setelah perintah. Urutan bebas.",
        hidden: false,
        permissions: &[],
        run: Arc::new(|ctx| Box::pin(run_sticker(ctx))),
    });

    handler.register(Command {
        name: "meme",
        aliases: &["mim", "smeme"],
        category: "media",
        description: "Menambahkan teks atas/bawah ke foto menjadi meme",
        usage: "meme <teks atas>|<teks bawah> [-s]",
        example: "meme ketika bug|tapi lulus build",
        guide: "Kirim foto dengan caption perintah ini, atau balas fotonya. Pisahkan teks atas dan bawah dengan tanda `|`; salah satunya boleh kosong.\nTambahkan *-s* (atau pakai alias *smeme*) untuk mengirim hasilnya sebagai stiker.\nContoh: `meme atas|bawah` atau `meme cuma teks atas`.",
        hidden: false,
        permissions: &[],
        run: Arc::new(|ctx| Box::pin(run_meme(ctx))),
    });

    handler.register(Command {
        name: "quote",
        aliases: &["q", "qc"],
        category: "media",
        description: "Membuat stiker kutipan dari teks atau pesan yang dibalas",
        usage: "quote <teks> [--img]",
        example: "quote --img (balas pesan)  |  quote halo semua",
        guide: "",
        hidden: false,
        permissions: &[],
        run: Arc::new(|ctx| Box::pin(run_quote(ctx))),
    });

    handler.use_middleware(Arc::new(|ctx| Box::pin(audio_sticker_middleware(ctx))));
}

fn split_flag(args: &[String], names: &[&str]) -> (Vec<String>, bool) {
    let mut rest = Vec::with_capacity(args.len());
    let mut found = false;
    for a in args {
        if names.iter().any(|n| a.eq_ignore_ascii_case(n)) {
            found = true;
        } else {
            rest.push(a.clone());
        }
    }
    (rest, found)
}

fn sticker_meta(args: &[String]) -> (String, String) {
    let mut pack = std::env::var("STICKER_NAME")
        .ok()
        .filter(|s| !s.is_empty())
        .unwrap_or_else(|| "Bot".to_string());
    let mut publisher = std::env::var("STICKER_PUBLISHER")
        .ok()
        .filter(|s| !s.is_empty())
        .unwrap_or_else(|| "Bot".to_string());

    if !args.is_empty() {
        let joined = args.join(" ");
        let mut parts = joined.splitn(2, '|');
        pack = parts.next().unwrap_or("").trim().to_string();
        publisher = parts.next().unwrap_or("").trim().to_string();
    }
    (pack, publisher)
}

#[derive(Clone, Copy, PartialEq, Eq)]
enum SaMode {
    Quote,
    Sticker,
    Audio,
}

fn sa_mode_for(msg: &wa::Message, quoted: Option<&wa::Message>) -> SaMode {
    if msg.video_message.is_set() || quoted.is_some_and(|q| q.video_message.is_set()) {
        return SaMode::Audio;
    }
    if msg.image_message.is_set()
        || quoted.is_some_and(|q| q.image_message.is_set())
        || msg.sticker_message.is_set()
        || quoted.is_some_and(|q| q.sticker_message.is_set())
    {
        return SaMode::Sticker;
    }
    SaMode::Quote
}

fn could_be_audio(mimetype: &str, filename: &str) -> bool {
    let ext = Path::new(filename)
        .extension()
        .and_then(|e| e.to_str())
        .map(|s| format!(".{}", s.to_lowercase()))
        .unwrap_or_default();
    if matches!(
        ext.as_str(),
        ".mp3"
            | ".m4a"
            | ".aac"
            | ".ogg"
            | ".opus"
            | ".oga"
            | ".wav"
            | ".flac"
            | ".amr"
            | ".wma"
            | ".aiff"
            | ".aif"
            | ".mp4"
            | ".mkv"
            | ".webm"
            | ".mov"
            | ".3gp"
            | ".m4v"
    ) {
        return true;
    }
    mimetype.starts_with("audio/")
        || mimetype.starts_with("video/")
        || mimetype == "application/ogg"
}

async fn run_sticker(ctx: &mut Ctx) {
    let (args, mut with_audio) = split_flag(&ctx.arguments, &["-a", "-audio"]);
    let quoted = get_quoted_message(&ctx.message).cloned();

    if ctx.cmd == "sa" {
        match sa_mode_for(&ctx.message, quoted.as_ref()) {
            SaMode::Audio => with_audio = true,
            SaMode::Sticker => with_audio = false,
            SaMode::Quote => {
                run_quote(ctx).await;
                return;
            }
        }
    }

    let (pack_name, publisher) = sticker_meta(&args);

    enum MediaPick {
        Image(wa::message::ImageMessage),
        Video(wa::message::VideoMessage),
        Sticker(wa::message::StickerMessage),
    }

    let pick = if let Some(m) = ctx.message.image_message.as_option() {
        Some(MediaPick::Image(m.clone()))
    } else if let Some(m) = quoted.as_ref().and_then(|q| q.image_message.as_option()) {
        Some(MediaPick::Image(m.clone()))
    } else if let Some(m) = ctx.message.video_message.as_option() {
        Some(MediaPick::Video(m.clone()))
    } else if let Some(m) = quoted.as_ref().and_then(|q| q.video_message.as_option()) {
        Some(MediaPick::Video(m.clone()))
    } else if let Some(m) = quoted.as_ref().and_then(|q| q.sticker_message.as_option()) {
        Some(MediaPick::Sticker(m.clone()))
    } else {
        ctx.message
            .sticker_message
            .as_option()
            .map(|m| MediaPick::Sticker(m.clone()))
    };

    let Some(pick) = pick else {
        ctx.usage("Kirim atau balas foto, video, atau stiker.")
            .await;
        return;
    };

    if with_audio {
        let MediaPick::Video(vid) = pick else {
            ctx.usage("Opsi -a hanya bisa dipakai pada video bersuara.")
                .await;
            return;
        };
        let data = match ctx.download_media(&vid).await {
            Ok(d) => d,
            Err(e) => {
                ctx.reply(format!("❌ Gagal mengunduh video: {e}")).await;
                return;
            }
        };
        send_audio_sticker(ctx, data, &pack_name, &publisher).await;
        return;
    }

    match pick {
        MediaPick::Image(img) => {
            let data = match ctx.download_media(&img).await {
                Ok(d) => d,
                Err(e) => {
                    ctx.reply(format!("❌ Gagal mengunduh media: {e}")).await;
                    return;
                }
            };
            send_image_sticker(ctx, &data, &pack_name, &publisher).await;
        }
        MediaPick::Video(vid) => {
            let data = match ctx.download_media(&vid).await {
                Ok(d) => d,
                Err(e) => {
                    ctx.reply(format!("❌ Gagal mengunduh media: {e}")).await;
                    return;
                }
            };
            let webp = match tokio::task::spawn_blocking(move || {
                media_convert::convert_video_to_webp(&data)
            })
            .await
            {
                Ok(Ok(w)) => w,
                Ok(Err(e)) => {
                    ctx.reply(format!("❌ Gagal membuat stiker: {e}")).await;
                    return;
                }
                Err(e) => {
                    ctx.reply(format!("❌ Gagal membuat stiker: {e}")).await;
                    return;
                }
            };
            send_sticker(ctx, &webp, &pack_name, &publisher).await;
        }
        MediaPick::Sticker(st) => {
            let data = match ctx.download_media(&st).await {
                Ok(d) => d,
                Err(e) => {
                    ctx.reply(format!("❌ Gagal mengunduh media: {e}")).await;
                    return;
                }
            };
            send_sticker(ctx, &data, &pack_name, &publisher).await;
        }
    }
}

async fn send_image_sticker(ctx: &Ctx, img: &[u8], pack_name: &str, publisher: &str) {
    let img_vec = img.to_vec();
    let webp = match tokio::task::spawn_blocking(move || media_convert::convert_image_to_webp(&img_vec))
        .await
    {
        Ok(Ok(w)) => w,
        Ok(Err(e)) => {
            ctx.reply(format!("❌ Gagal membuat stiker: {e}")).await;
            return;
        }
        Err(e) => {
            ctx.reply(format!("❌ Gagal membuat stiker: {e}")).await;
            return;
        }
    };
    send_sticker(ctx, &webp, pack_name, publisher).await;
}

async fn send_sticker(ctx: &Ctx, webp: &[u8], pack_name: &str, publisher: &str) {
    match exif::inject_exif(webp, pack_name, publisher) {
        Ok(final_sticker) => ctx.send_sticker(final_sticker).await,
        Err(e) => {
            ctx.reply(format!("❌ Gagal menambahkan metadata stiker: {e}"))
                .await
        }
    }
}

async fn send_audio_sticker(ctx: &Ctx, video_data: Vec<u8>, pack_name: &str, publisher: &str) {
    let v1 = video_data.clone();
    let webp = match tokio::task::spawn_blocking(move || media_convert::convert_video_to_webp(&v1)).await {
        Ok(Ok(w)) => w,
        Ok(Err(e)) => {
            ctx.reply(format!("❌ Gagal membuat stiker: {e}")).await;
            return;
        }
        Err(e) => {
            ctx.reply(format!("❌ Gagal membuat stiker: {e}")).await;
            return;
        }
    };
    let (ogg, secs) =
        match tokio::task::spawn_blocking(move || media_convert::convert_audio_to_ogg(&video_data))
            .await
        {
            Ok(Ok(r)) => r,
            Ok(Err(e)) => {
                ctx.reply(format!(
                    "❌ Gagal mengambil suara dari video (video tanpa audio?): {e}"
                ))
                .await;
                return;
            }
            Err(e) => {
                ctx.reply(format!("❌ Gagal mengambil suara: {e}")).await;
                return;
            }
        };
    send_sticker_with_audio(ctx, &webp, ogg, secs, 512, 512, true, pack_name, publisher).await;
}

async fn send_sticker_with_audio(
    ctx: &Ctx,
    webp: &[u8],
    ogg: Vec<u8>,
    seconds: u32,
    width: u32,
    height: u32,
    animated: bool,
    pack_name: &str,
    publisher: &str,
) {
    if ogg.len() > media_convert::MAX_STICKER_SIZE {
        ctx.reply("❌ Audio stiker harus di bawah 1 MB.").await;
        return;
    }
    let final_sticker = match exif::inject_sound_exif(webp, pack_name, publisher, &ogg) {
        Ok(s) => s,
        Err(e) => {
            ctx.reply(format!("❌ Gagal menyiapkan stiker: {e}")).await;
            return;
        }
    };
    if let Err(e) = ctx
        .send_audio_sticker(final_sticker, ogg, seconds, width, height, animated)
        .await
    {
        ctx.reply(format!("❌ Gagal mengirim stiker bersuara: {e}"))
            .await;
    }
}

async fn audio_sticker_middleware(ctx: &mut Ctx) -> bool {
    let Some(sticker) = get_quoted_message(&ctx.message)
        .and_then(|q| q.sticker_message.as_option())
        .cloned()
    else {
        return false;
    };

    let (audio_bytes, silent) = if let Some(aud) = ctx.message.audio_message.as_option() {
        match ctx.download_media(aud).await {
            Ok(d) => (d, false),
            Err(e) => {
                ctx.reply(format!("❌ Gagal mengunduh audio: {e}")).await;
                return true;
            }
        }
    } else if let Some(doc) = ctx.message.document_message.as_option() {
        let mime = doc.mimetype.as_deref().unwrap_or("");
        let fname = doc.file_name.as_deref().unwrap_or("");
        if !could_be_audio(mime, fname) {
            return false;
        }
        match ctx.download_media(doc).await {
            Ok(d) => (d, true),
            Err(e) => {
                ctx.reply(format!("❌ Gagal mengunduh audio: {e}")).await;
                return true;
            }
        }
    } else {
        return false;
    };

    let (args, _) = split_flag(&ctx.arguments, &["-a", "-audio"]);
    let (pack_name, publisher) = sticker_meta(&args);

    let (ogg, secs) =
        match tokio::task::spawn_blocking(move || media_convert::convert_audio_to_ogg(&audio_bytes))
            .await
        {
            Ok(Ok(r)) => r,
            Ok(Err(e)) => {
                if silent {
                    return false;
                }
                ctx.reply(format!("❌ Gagal mengonversi audio: {e}")).await;
                return true;
            }
            Err(_) => return false,
        };

    let webp_data = match ctx.download_media(&sticker).await {
        Ok(d) => d,
        Err(e) => {
            ctx.reply(format!("❌ Gagal mengunduh stiker: {e}")).await;
            return true;
        }
    };
    send_sticker_with_audio(
        ctx,
        &webp_data,
        ogg,
        secs,
        sticker.width.unwrap_or(512),
        sticker.height.unwrap_or(512),
        sticker.is_animated.unwrap_or(false),
        &pack_name,
        &publisher,
    )
    .await;
    true
}

// --- Meme ---

async fn run_meme(ctx: &mut Ctx) {
    let (args, mut as_sticker) = split_flag(&ctx.arguments, &["-s"]);
    if ctx.cmd == "smeme" {
        as_sticker = true;
    }
    if args.is_empty() {
        ctx.usage("Teks meme belum dikirim.").await;
        return;
    }

    let img_msg = ctx
        .message
        .image_message
        .as_option()
        .or_else(|| get_quoted_message(&ctx.message).and_then(|q| q.image_message.as_option()))
        .cloned();
    let Some(img_msg) = img_msg else {
        ctx.usage("Kirim atau balas sebuah foto bersama perintah ini.")
            .await;
        return;
    };

    let (top, bottom) = split_meme_text(&args.join(" "));
    if top.is_empty() && bottom.is_empty() {
        ctx.usage("Teks meme kosong.").await;
        return;
    }

    let data = match ctx.download_media(&img_msg).await {
        Ok(d) => d,
        Err(e) => {
            ctx.reply(format!("❌ Gagal mengunduh foto: {e}")).await;
            return;
        }
    };

    let out = match tokio::task::spawn_blocking(move || render_meme(&data, &top, &bottom)).await {
        Ok(Ok(bytes)) => bytes,
        Ok(Err(e)) => {
            ctx.reply(format!("❌ Gagal membuat meme: {e}")).await;
            return;
        }
        Err(e) => {
            ctx.reply(format!("❌ Gagal membuat meme: {e}")).await;
            return;
        }
    };

    if as_sticker {
        let (pack, pub_) = sticker_meta(&[]);
        send_image_sticker(ctx, &out, &pack, &pub_).await;
    } else {
        ctx.send_image(out, "").await;
    }
}

pub fn split_meme_text(text: &str) -> (String, String) {
    match text.split_once('|') {
        Some((t, b)) => (t.trim().to_string(), b.trim().to_string()),
        None => (text.trim().to_string(), String::new()),
    }
}

pub fn render_meme(img_data: &[u8], top: &str, bottom: &str) -> Result<Vec<u8>> {
    let mut img = image::load_from_memory(img_data).context("baca foto")?;
    let (w, h) = (img.width(), img.height());
    if w == 0 || h == 0 {
        bail!("foto tidak valid");
    }
    if w > 2048 || h > 2048 {
        img = img.resize(2048, 2048, FilterType::Lanczos3);
    }
    let mut canvas = img.to_rgba8();
    let (cw, ch) = (canvas.width(), canvas.height());

    let font = FontRef::try_from_slice(BOLD_FONT_BYTES).context("siapkan font")?;
    let font_size = ((ch as f32) / 10.0).max(18.0);
    let scaled = font.as_scaled(PxScale::from(font_size));
    let ascent = scaled.ascent();
    let descent = -scaled.descent();
    let line_height = font_size + 10.0;
    let max_width = (cw as f32 - 10.0).max(1.0);
    let stroke = ((font_size as i32) / 12).clamp(2, 12);

    let top_lines = wrap_meme_text(&font, font_size, top, max_width);
    draw_outlined_lines(&mut canvas, &font, font_size, &top_lines, stroke, |i| {
        i as f32 * line_height + ascent
    });

    let bottom_lines = wrap_meme_text(&font, font_size, bottom, max_width);
    let total_bottom = bottom_lines.len();
    draw_outlined_lines(&mut canvas, &font, font_size, &bottom_lines, stroke, |i| {
        ch as f32 - descent - (total_bottom - 1 - i) as f32 * line_height
    });

    let rgb = DynamicImage::ImageRgba8(canvas).to_rgb8();
    let mut out = Cursor::new(Vec::new());
    let mut enc = image::codecs::jpeg::JpegEncoder::new_with_quality(&mut out, 90);
    enc.encode_image(&DynamicImage::ImageRgb8(rgb))
        .context("encode meme")?;
    Ok(out.into_inner())
}

fn draw_outlined_lines(
    dst: &mut image::RgbaImage,
    font: &FontRef<'_>,
    size: f32,
    lines: &[String],
    stroke: i32,
    baseline: impl Fn(usize) -> f32,
) {
    let black = Rgba([0, 0, 0, 255]);
    let white = Rgba([255, 255, 255, 255]);
    let w = dst.width() as f32;
    for (i, line) in lines.iter().enumerate() {
        let lw = measure_text(font, size, line);
        let x = (w - lw) / 2.0;
        let y = baseline(i);
        for dy in -stroke..=stroke {
            for dx in -stroke..=stroke {
                if dx == 0 && dy == 0 {
                    continue;
                }
                draw_text_line(dst, font, size, black, line, x + dx as f32, y + dy as f32);
            }
        }
        draw_text_line(dst, font, size, white, line, x, y);
    }
}

fn wrap_meme_text(font: &FontRef<'_>, size: f32, text: &str, max_width: f32) -> Vec<String> {
    let words: Vec<&str> = text.split_whitespace().collect();
    if words.is_empty() {
        return Vec::new();
    }
    let mut lines = Vec::new();
    let mut line = String::new();
    for raw_word in words {
        let mut word = raw_word.to_string();
        while measure_text(font, size, &word) > max_width {
            let cut = longest_fitting_prefix(font, size, &word, max_width);
            if cut.is_empty() {
                break;
            }
            if !line.is_empty() {
                lines.push(std::mem::take(&mut line));
            }
            word = word[cut.len()..].to_string();
            lines.push(cut);
        }
        if word.is_empty() {
            continue;
        }
        let candidate = if line.is_empty() {
            word.clone()
        } else {
            format!("{line} {word}")
        };
        if line.is_empty() || measure_text(font, size, &candidate) <= max_width {
            line = candidate;
        } else {
            lines.push(line);
            line = word;
        }
    }
    if !line.is_empty() {
        lines.push(line);
    }
    lines
}

fn longest_fitting_prefix(font: &FontRef<'_>, size: f32, s: &str, max_width: f32) -> String {
    let mut out = String::new();
    for ch in s.chars() {
        let mut next = out.clone();
        next.push(ch);
        if measure_text(font, size, &next) > max_width {
            break;
        }
        out.push(ch);
    }
    out
}

// --- Quote ---

#[derive(Serialize)]
struct QuoteApiRequest {
    #[serde(rename = "type")]
    kind: &'static str,
    format: &'static str,
    #[serde(rename = "backgroundColor")]
    background_color: &'static str,
    width: usize,
    height: usize,
    scale: usize,
    messages: Vec<QuoteMessage>,
}

#[derive(Serialize)]
struct QuoteMessage {
    entities: Vec<serde_json::Value>,
    avatar: bool,
    from: QuoteFrom,
    #[serde(skip_serializing_if = "String::is_empty")]
    text: String,
    #[serde(rename = "replyMessage", skip_serializing_if = "Option::is_none")]
    reply_message: Option<QuoteReplyMessage>,
}

#[derive(Serialize)]
struct QuoteFrom {
    id: String,
    name: String,
    photo: QuotePhoto,
}

#[derive(Serialize)]
struct QuotePhoto {
    #[serde(skip_serializing_if = "String::is_empty")]
    url: String,
    #[serde(rename = "createImageLatters", skip_serializing_if = "std::ops::Not::not")]
    create_image_latters: bool,
}

#[derive(Serialize)]
struct QuoteReplyMessage {
    #[serde(rename = "chatId")]
    chat_id: String,
    name: String,
    text: String,
}

#[derive(Deserialize)]
struct QuoteApiResponse {
    #[serde(default)]
    result: QuoteApiInner,
    #[serde(default)]
    image: String,
}

#[derive(Default, Deserialize)]
struct QuoteApiInner {
    #[serde(default)]
    image: String,
}

fn quote_http() -> &'static reqwest::Client {
    static HTTP: OnceLock<reqwest::Client> = OnceLock::new();
    HTTP.get_or_init(|| {
        reqwest::Client::builder()
            .timeout(Duration::from_secs(60))
            .build()
            .expect("quote http client")
    })
}

async fn run_quote(ctx: &mut Ctx) {
    let quote_url = std::env::var("QUOTE_URL").unwrap_or_default();
    if quote_url.trim().is_empty() {
        ctx.reply("⚙️ Fitur quote belum dikonfigurasi.").await;
        return;
    }

    let mut send_as_image = false;
    let mut words = Vec::new();
    for a in &ctx.arguments {
        if matches!(a.as_str(), "--img" | "-img" | "—img" | "–img") {
            send_as_image = true;
        } else {
            words.push(a.clone());
        }
    }

    let text_args = words.join(" ");
    let quoted = get_quoted_message(&ctx.message).cloned();
    let quoted_ctx = get_context_info(&ctx.message).cloned();

    let text = if !text_args.is_empty() {
        text_args.clone()
    } else {
        quoted
            .as_ref()
            .map(|q| message_text(q).to_string())
            .unwrap_or_default()
    };
    if text.is_empty() {
        ctx.usage("Teks kutipan kosong.").await;
        return;
    }

    let mut sender_jid = ctx.sender_jid();
    let mut sender_name = ctx.sender_name();

    let quoted_sender = quoted_ctx
        .as_ref()
        .and_then(|ci| ci.participant.as_deref())
        .and_then(parse_jid)
        .map(|j| j.to_non_ad());

    let quoted_sender_name = quoted_sender.as_ref().map(|j| {
        let name = ctx.db.lookup_user_push_name(&j.to_string(), &j.to_string());
        if name.is_empty() {
            format!("+{}", j.user)
        } else {
            name
        }
    });

    if text_args.is_empty() {
        if let (Some(qj), Some(qn)) = (quoted_sender.clone(), quoted_sender_name.clone()) {
            sender_jid = qj;
            sender_name = qn;
        }
    }

    let mut photo = QuotePhoto {
        url: String::new(),
        create_image_latters: true,
    };
    let pic_req = ProfilePictureRequest::new(
        ProfilePictureTarget::Contact(&sender_jid),
        ProfilePictureType::Full,
    );
    if let Ok(Ok(ProfilePictureLookup::Found(pic))) =
        tokio::time::timeout(Duration::from_secs(8), ctx.client.pictures().lookup(pic_req)).await
    {
        if !pic.url.is_empty() {
            photo.url = pic.url;
            photo.create_image_latters = false;
        }
    }

    let reply_message = if !text_args.is_empty() {
        if let (Some(qj), Some(qn), Some(qmsg)) = (quoted_sender, quoted_sender_name, quoted) {
            let qt = message_text(&qmsg);
            if !qt.is_empty() {
                Some(QuoteReplyMessage {
                    chat_id: qj.user.to_string(),
                    name: qn,
                    text: qt.to_string(),
                })
            } else {
                None
            }
        } else {
            None
        }
    } else {
        None
    };

    let size = if text.len() >= 170 { 1024 } else { 520 };
    let payload = QuoteApiRequest {
        kind: "quote",
        format: "webp",
        background_color: "#1b1429",
        width: size,
        height: size,
        scale: 2,
        messages: vec![QuoteMessage {
            entities: Vec::new(),
            avatar: true,
            from: QuoteFrom {
                id: sender_jid.user.to_string(),
                name: sender_name,
                photo,
            },
            text,
            reply_message,
        }],
    };

    let image_data = match call_quote_api(&quote_url, &payload).await {
        Ok(d) => d,
        Err(e) => {
            ctx.reply(format!("❌ {e}")).await;
            return;
        }
    };

    if send_as_image {
        ctx.send_image(image_data, "").await;
        return;
    }

    match exif::inject_exif(&image_data, "Quote", "Bot") {
        Ok(st) => ctx.send_sticker(st).await,
        Err(_) => ctx.send_sticker(image_data).await,
    }
}

async fn call_quote_api(quote_url: &str, payload: &QuoteApiRequest) -> Result<Vec<u8>> {
    let resp = quote_http()
        .post(quote_url)
        .json(payload)
        .send()
        .await
        .context("gagal menghubungi layanan quote")?;
    let status = resp.status();
    let out: QuoteApiResponse = resp
        .json()
        .await
        .with_context(|| format!("layanan quote membalas tidak valid ({status})"))?;
    let b64 = if !out.result.image.is_empty() {
        out.result.image
    } else {
        out.image
    };
    if b64.is_empty() {
        bail!("layanan quote tidak mengembalikan gambar ({status})");
    }
    base64::engine::general_purpose::STANDARD
        .decode(b64)
        .context("gagal membaca gambar dari layanan quote")
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_meme_split_and_render() {
        assert_eq!(
            split_meme_text("atas | bawah"),
            ("atas".into(), "bawah".into())
        );
        assert_eq!(split_meme_text("cuma atas"), ("cuma atas".into(), String::new()));

        let img = image::RgbImage::from_pixel(400, 300, image::Rgb([40, 60, 80]));
        let mut png = Cursor::new(Vec::new());
        DynamicImage::ImageRgb8(img)
            .write_to(&mut png, image::ImageFormat::Png)
            .unwrap();
        let meme = render_meme(&png.into_inner(), "KETIKA REFACTOR", "KE RUST").unwrap();
        let dec = image::load_from_memory(&meme).unwrap();
        assert_eq!(dec.width(), 400);
        assert_eq!(dec.height(), 300);
    }
}
