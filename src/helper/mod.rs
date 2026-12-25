pub mod exif;
pub mod media_convert;

use std::sync::Arc;
use std::sync::atomic::{AtomicU64, Ordering};

use anyhow::Result;
use whatsapp_rust::waproto::protobuf::MessageField;
use whatsapp_rust::waproto::whatsapp as wa;

use crate::api::{FormatSession, SESSION_TTL, YtDownloadResult, YtFormat, download_url};
use crate::context::{Ctx, text_message};

static NEXT_FORMAT_SESSION_ID: AtomicU64 = AtomicU64::new(1);

pub async fn send_media(ctx: &Ctx, mut data: Vec<u8>, mut mime: String, caption: &str) {
    if ctx.audio_only {
        match media_convert::convert_to_mp3(&data) {
            Ok(mp3) => {
                data = mp3;
                mime = "audio/mpeg".to_string();
            }
            Err(err) if !mime.starts_with("image/") => {
                ctx.send(format!(
                    "⚠️ Media tidak bisa dikonversi ke mp3 ({err}), dikirim sebagai dokumen."
                ))
                .await;
                send_as_document(ctx, data, &mime, caption).await;
                return;
            }
            Err(_) => {
                ctx.send("⚠️ Media tidak bisa dikonversi ke mp3, dikirim dalam bentuk aslinya.")
                    .await;
            }
        }
    }
    if ctx.document_only {
        send_as_document(ctx, data, &mime, caption).await;
        return;
    }
    if mime.starts_with("video/mp4") || mime.starts_with("video/3gpp") {
        ctx.send_video(data, caption).await;
    } else if mime.starts_with("image/") {
        ctx.send_image(data, caption).await;
    } else if mime.starts_with("audio/") {
        ctx.send_audio(data).await;
    } else {
        send_as_document(ctx, data, &mime, caption).await;
    }
}

pub async fn download_and_send(ctx: &Ctx, raw_url: &str, caption: &str) -> Result<()> {
    let (data, mime) = download_url(raw_url).await?;
    send_media(ctx, data, mime, caption).await;
    Ok(())
}

async fn send_as_document(ctx: &Ctx, data: Vec<u8>, mime: &str, caption: &str) {
    let mut name = sanitize_filename(caption);
    if name.is_empty() {
        name = "media".to_string();
    }
    ctx.send_document(data, caption, &format!("{}{}", name, ext_by_mime(mime)))
        .await;
}

pub fn ext_by_mime(mime: &str) -> &'static str {
    if mime.starts_with("video/mp4") {
        ".mp4"
    } else if mime.starts_with("video/webm") {
        ".webm"
    } else if mime.starts_with("video/quicktime") {
        ".mov"
    } else if mime.starts_with("video/x-matroska") {
        ".mkv"
    } else if mime.starts_with("video/") {
        ".video"
    } else if mime.starts_with("image/jpeg") {
        ".jpg"
    } else if mime.starts_with("image/png") {
        ".png"
    } else if mime.starts_with("image/gif") {
        ".gif"
    } else if mime.starts_with("image/webp") {
        ".webp"
    } else if mime.starts_with("audio/mpeg") || mime.starts_with("audio/mp3") {
        ".mp3"
    } else if mime.starts_with("audio/") {
        ".m4a"
    } else {
        ".bin"
    }
}

pub fn sanitize_filename(name: &str) -> String {
    let cleaned: String = name
        .chars()
        .map(|c| match c {
            '/' | '\\' | ':' | '*' | '?' | '"' | '<' | '>' | '|' => '_',
            '\n' | '\r' | '\t' => ' ',
            other => other,
        })
        .collect();
    let trimmed = cleaned.trim();
    trimmed.chars().take(100).collect()
}

pub fn format_size(bytes: i64) -> String {
    if bytes <= 0 {
        return "? MB".to_string();
    }
    if bytes < 1024 * 1024 {
        return format!("{} KB", bytes / 1024);
    }
    format!("{:.1} MB", bytes as f64 / (1024.0 * 1024.0))
}

pub fn format_list(res: &YtDownloadResult) -> String {
    let mut out = format!("🎬 *{}*\n\n*Video*\n", res.title);
    for f in &res.video_formats {
        if !f.url.is_empty() {
            out.push_str(&format!(
                "• {} — {} {} ({})\n",
                f.format_id,
                f.resolution,
                f.ext,
                format_size(f.filesize)
            ));
        }
    }
    out.push_str(
        "\nBalas *audio* atau *mp3* untuk audio terbaik, atau balas kode format video di atas, contoh: *18*",
    );
    out
}

pub async fn send_format_picker(ctx: &Ctx, res: YtDownloadResult) {
    let (chat, sender) = ctx.session_ids();
    let caption = format_list(&res);

    let mut sent: Option<wa::Message> = None;
    if !res.video_id.is_empty() {
        let thumb_url = format!("https://i.ytimg.com/vi/{}/hqdefault.jpg", res.video_id);
        if let Ok((thumb, _)) = download_url(&thumb_url).await {
            if let Ok(img) = ctx.upload_image(thumb, &caption).await {
                let mut m = wa::Message::default();
                m.image_message = MessageField::some(img);
                sent = Some(m);
            }
        }
    }
    let msg = sent.unwrap_or_else(|| text_message(caption, None));

    let old_id = ctx
        .sessions
        .formats
        .get(&chat, &sender)
        .map(|s| s.message_id)
        .unwrap_or_default();

    let id = ctx
        .edit_or_resend(&old_id, msg.clone())
        .await
        .unwrap_or_default();

    let session_id = NEXT_FORMAT_SESSION_ID.fetch_add(1, Ordering::Relaxed);
    let session = FormatSession {
        id: session_id,
        result: Arc::new(res),
        message_id: id.clone(),
        message: msg,
        document_only: ctx.document_only,
    };
    ctx.sessions.formats.set(&chat, &sender, session);

    let sessions = ctx.sessions.clone();
    ctx.revoke_after(id, SESSION_TTL, move || {
        sessions
            .formats
            .delete_where(&chat, &sender, |s| s.id == session_id)
    });
}

pub async fn send_selected_format(ctx: &mut Ctx, session: &FormatSession, format_id: &str) {
    let Some(f) = session.result.find(format_id).cloned() else {
        ctx.reply(format!(
            "❌ Format *{format_id}* tidak tersedia. Balas daftar format dengan kode yang ada."
        ))
        .await;
        return;
    };
    send_session_format(ctx, session, &f, &format!("📥 Mengunduh format {format_id}...")).await;
}

pub async fn send_best_audio(ctx: &mut Ctx, session: &FormatSession) {
    let Some(f) = session.result.best_playable_audio().cloned() else {
        ctx.reply("❌ Tidak ada format audio yang bisa diputar. Balas kode format audio dari daftar.")
            .await;
        return;
    };
    send_session_format(ctx, session, &f, "📥 Mengunduh audio...").await;
}

async fn send_session_format(ctx: &mut Ctx, session: &FormatSession, f: &YtFormat, progress: &str) {
    if session.document_only {
        ctx.document_only = true;
    }
    let _ = ctx
        .edit_or_resend(
            &session.message_id,
            replace_picker_text(&session.message, progress),
        )
        .await;
    if let Err(err) = download_and_send(ctx, &f.url, &session.result.title).await {
        ctx.reply(format!("❌ Gagal mengunduh: {err}")).await;
    }
}

fn replace_picker_text(msg: &wa::Message, text: &str) -> wa::Message {
    let mut clone = msg.clone();
    if let Some(img) = clone.image_message.as_option_mut() {
        img.caption = Some(text.to_string());
        return clone;
    }
    if let Some(ext) = clone.extended_text_message.as_option_mut() {
        ext.text = Some(text.to_string());
        return clone;
    }
    text_message(text.to_string(), None)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_sanitize_and_mime_ext() {
        assert_eq!(sanitize_filename("a/b:c*d?e"), "a_b_c_d_e");
        assert_eq!(ext_by_mime("video/mp4"), ".mp4");
        assert_eq!(ext_by_mime("audio/mpeg"), ".mp3");
        assert_eq!(ext_by_mime("application/octet-stream"), ".bin");
        assert_eq!(format_size(512_000), "500 KB");
        assert_eq!(format_size(2 * 1024 * 1024), "2.0 MB");
    }
}
