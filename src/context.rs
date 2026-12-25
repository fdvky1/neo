use std::str::FromStr;
use std::sync::Arc;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use anyhow::{Context, Result, bail};
use whatsapp_rust::download::{DownloadLimits, Downloadable};
use whatsapp_rust::prelude::*;
use whatsapp_rust::upload::UploadOptions;
use whatsapp_rust::wacore::download::MediaType;
use whatsapp_rust::waproto::protobuf::MessageField;
use whatsapp_rust::waproto::whatsapp as wa;

use crate::api::PickerSessions;
use crate::core::Handler;
use crate::database::Database;

pub struct Ctx {
    pub client: Arc<Client>,
    pub db: Database,
    pub sessions: Arc<PickerSessions>,
    pub handler: Arc<Handler>,
    pub info: MessageInfo,
    pub raw_message: wa::Message,
    pub message: wa::Message,
    pub arguments: Vec<String>,
    pub prefix: String,
    pub cmd: String,
    pub command_info: String,
    pub audio_only: bool,
    pub document_only: bool,
}

impl Ctx {
    pub fn new(
        client: Arc<Client>,
        db: Database,
        sessions: Arc<PickerSessions>,
        handler: Arc<Handler>,
        info: MessageInfo,
        raw_message: wa::Message,
        prefix: String,
        cmd: String,
        arguments: Vec<String>,
    ) -> Self {
        let message = unwrap_message(&raw_message).clone();
        Self {
            client,
            db,
            sessions,
            handler,
            info,
            raw_message,
            message,
            arguments,
            prefix,
            cmd,
            command_info: String::new(),
            audio_only: false,
            document_only: false,
        }
    }

    pub fn sender_jid(&self) -> Jid {
        self.info.source.sender.to_non_ad()
    }

    pub fn chat_jid(&self) -> &Jid {
        &self.info.source.chat
    }

    pub fn is_group(&self) -> bool {
        self.info.source.is_group
    }

    pub fn is_from_me(&self) -> bool {
        self.info.source.is_from_me
    }

    pub fn prefix(&self) -> &str {
        if self.prefix.is_empty() {
            "."
        } else {
            &self.prefix
        }
    }

    pub fn arg(&self, index: usize) -> &str {
        self.arguments.get(index).map(String::as_str).unwrap_or("")
    }

    pub fn full_args(&self) -> String {
        self.args_from(0)
    }

    pub fn args_from(&self, i: usize) -> String {
        if i >= self.arguments.len() {
            String::new()
        } else {
            self.arguments[i..].join(" ")
        }
    }

    pub fn session_ids(&self) -> (String, String) {
        (
            self.chat_jid().to_string(),
            self.sender_jid().to_string(),
        )
    }

    pub fn sender_name(&self) -> String {
        if !self.info.push_name.is_empty() {
            self.info.push_name.to_string()
        } else {
            format!("+{}", self.sender_jid().user)
        }
    }

    pub fn identities(&self) -> (String, String) {
        split_identities(&self.info.source.sender, self.info.source.sender_alt.as_ref())
    }

    pub async fn reply(&self, text: impl Into<String>) {
        let msg = text_message(text.into(), Some(with_reply(&self.info, &self.raw_message)));
        let _ = self.client.send_message(self.chat_jid(), msg).await;
    }

    pub async fn send(&self, text: impl Into<String>) {
        let msg = text_message(text.into(), None);
        let _ = self.client.send_message(self.chat_jid(), msg).await;
    }

    pub async fn usage(&self, problem: &str) {
        self.reply(format!("⚠️ {}\n\n{}", problem, self.command_info))
            .await;
    }

    pub async fn send_message_id(&self, msg: wa::Message) -> Result<String> {
        let res = self
            .client
            .send_message(self.chat_jid(), msg)
            .await
            .map_err(|e| anyhow::anyhow!("{e}"))?;
        Ok(res.message_id.to_string())
    }

    pub async fn edit_message(&self, id: &str, content: wa::Message) -> Result<()> {
        let msg_id = MessageId::new(id).map_err(|e| anyhow::anyhow!("{e}"))?;
        let target = MessageRef::new(self.chat_jid(), msg_id, None, true).map_err(|e| anyhow::anyhow!("{e}"))?;
        self.client
            .edit_message(EditRequest::new(target, content))
            .await
            .map_err(|e| anyhow::anyhow!("{e}"))?;
        Ok(())
    }

    pub async fn revoke_message(&self, id: &str) -> Result<()> {
        let msg_id = MessageId::new(id).map_err(|e| anyhow::anyhow!("{e}"))?;
        let target = MessageRef::new(self.chat_jid(), msg_id, None, true).map_err(|e| anyhow::anyhow!("{e}"))?;
        self.client
            .revoke_message(&target)
            .await
            .map_err(|e| anyhow::anyhow!("{e}"))?;
        Ok(())
    }

    pub async fn edit_or_resend(&self, id: &str, content: wa::Message) -> Result<String> {
        if !id.is_empty() {
            if self.edit_message(id, content.clone()).await.is_ok() {
                return Ok(id.to_string());
            }
            let _ = self.revoke_message(id).await;
        }
        self.send_message_id(content).await
    }

    pub async fn edit_text_or_resend(&self, id: &str, text: &str) -> Result<String> {
        self.edit_or_resend(id, text_message(text.to_string(), None))
            .await
    }

    pub fn revoke_after(
        &self,
        id: String,
        ttl: Duration,
        expire: impl FnOnce() -> bool + Send + 'static,
    ) {
        if id.is_empty() {
            return;
        }
        let client = self.client.clone();
        let chat = self.chat_jid().clone();
        tokio::spawn(async move {
            tokio::time::sleep(ttl).await;
            if expire() {
                if let Ok(msg_id) = MessageId::new(&id) {
                    if let Ok(target) = MessageRef::new(&chat, msg_id, None, true) {
                        let _ = client.revoke_message(&target).await;
                    }
                }
            }
        });
    }

    pub async fn download_media<T: Downloadable>(&self, media: &T) -> Result<Vec<u8>> {
        self.client
            .download(media, DownloadLimits::default())
            .await
            .map_err(|e| anyhow::anyhow!("{e}"))
    }

    pub async fn upload_image(&self, bytes: Vec<u8>, caption: &str) -> Result<wa::message::ImageMessage> {
        let mime = detect_mime(&bytes);
        let resp = self
            .client
            .upload(bytes, MediaType::Image, UploadOptions::default())
            .await
            .map_err(|e| anyhow::anyhow!("{e}"))?;
        let mut msg = wa::message::ImageMessage::default();
        msg.caption = Some(caption.to_string());
        msg.mimetype = Some(mime);
        msg.url = Some(resp.url.clone());
        msg.direct_path = Some(resp.direct_path.clone());
        msg.media_key = Some(resp.media_key.to_vec());
        msg.file_enc_sha256 = Some(resp.file_enc_sha256.to_vec());
        msg.file_sha256 = Some(resp.file_sha256.to_vec());
        msg.file_length = Some(resp.file_length);
        Ok(msg)
    }

    pub async fn upload_video(&self, bytes: Vec<u8>, caption: &str) -> Result<wa::message::VideoMessage> {
        let mime = detect_mime(&bytes);
        let resp = self
            .client
            .upload(bytes, MediaType::Video, UploadOptions::default())
            .await
            .map_err(|e| anyhow::anyhow!("{e}"))?;
        let mut msg = wa::message::VideoMessage::default();
        msg.caption = Some(caption.to_string());
        msg.mimetype = Some(mime);
        msg.url = Some(resp.url.clone());
        msg.direct_path = Some(resp.direct_path.clone());
        msg.media_key = Some(resp.media_key.to_vec());
        msg.file_enc_sha256 = Some(resp.file_enc_sha256.to_vec());
        msg.file_sha256 = Some(resp.file_sha256.to_vec());
        msg.file_length = Some(resp.file_length);
        Ok(msg)
    }

    pub async fn upload_audio(&self, bytes: Vec<u8>) -> Result<wa::message::AudioMessage> {
        let mut mime = detect_mime(&bytes);
        if mime == "video/mp4" {
            mime = "audio/mp4".to_string();
        }
        let resp = self
            .client
            .upload(bytes, MediaType::Audio, UploadOptions::default())
            .await
            .map_err(|e| anyhow::anyhow!("{e}"))?;
        let mut msg = wa::message::AudioMessage::default();
        msg.mimetype = Some(mime);
        msg.url = Some(resp.url.clone());
        msg.direct_path = Some(resp.direct_path.clone());
        msg.media_key = Some(resp.media_key.to_vec());
        msg.file_enc_sha256 = Some(resp.file_enc_sha256.to_vec());
        msg.file_sha256 = Some(resp.file_sha256.to_vec());
        msg.file_length = Some(resp.file_length);
        Ok(msg)
    }

    pub async fn upload_document(
        &self,
        bytes: Vec<u8>,
        title: &str,
        filename: &str,
    ) -> Result<wa::message::DocumentMessage> {
        let mime = detect_mime(&bytes);
        let resp = self
            .client
            .upload(bytes, MediaType::Document, UploadOptions::default())
            .await
            .map_err(|e| anyhow::anyhow!("{e}"))?;
        let mut msg = wa::message::DocumentMessage::default();
        msg.title = Some(title.to_string());
        msg.file_name = Some(filename.to_string());
        msg.mimetype = Some(mime);
        msg.url = Some(resp.url.clone());
        msg.direct_path = Some(resp.direct_path.clone());
        msg.media_key = Some(resp.media_key.to_vec());
        msg.file_enc_sha256 = Some(resp.file_enc_sha256.to_vec());
        msg.file_sha256 = Some(resp.file_sha256.to_vec());
        msg.file_length = Some(resp.file_length);
        Ok(msg)
    }

    pub async fn upload_sticker(&self, bytes: Vec<u8>) -> Result<wa::message::StickerMessage> {
        let resp = self
            .client
            .upload(bytes, MediaType::Image, UploadOptions::default())
            .await
            .map_err(|e| anyhow::anyhow!("{e}"))?;
        let mut msg = wa::message::StickerMessage::default();
        msg.mimetype = Some("image/webp".to_string());
        msg.url = Some(resp.url.clone());
        msg.direct_path = Some(resp.direct_path.clone());
        msg.media_key = Some(resp.media_key.to_vec());
        msg.file_enc_sha256 = Some(resp.file_enc_sha256.to_vec());
        msg.file_sha256 = Some(resp.file_sha256.to_vec());
        msg.file_length = Some(resp.file_length);
        Ok(msg)
    }

    pub async fn send_image(&self, bytes: Vec<u8>, caption: &str) {
        match self.upload_image(bytes, caption).await {
            Ok(img) => {
                let _ = self
                    .client
                    .send_message(
                        self.chat_jid(),
                        {
                            let mut m = wa::Message::default();
                            m.image_message = MessageField::some(img);
                            m
                        },
                    )
                    .await;
            }
            Err(e) => self.reply(format!("Failed to upload image: {e}")).await,
        }
    }

    pub async fn send_video(&self, bytes: Vec<u8>, caption: &str) {
        match self.upload_video(bytes, caption).await {
            Ok(vid) => {
                let _ = self
                    .client
                    .send_message(
                        self.chat_jid(),
                        {
                            let mut m = wa::Message::default();
                            m.video_message = MessageField::some(vid);
                            m
                        },
                    )
                    .await;
            }
            Err(e) => self.reply(format!("Failed to upload video: {e}")).await,
        }
    }

    pub async fn send_audio(&self, bytes: Vec<u8>) {
        match self.upload_audio(bytes).await {
            Ok(aud) => {
                let _ = self
                    .client
                    .send_message(
                        self.chat_jid(),
                        {
                            let mut m = wa::Message::default();
                            m.audio_message = MessageField::some(aud);
                            m
                        },
                    )
                    .await;
            }
            Err(e) => self.reply(format!("Failed to upload audio: {e}")).await,
        }
    }

    pub async fn send_document(&self, bytes: Vec<u8>, title: &str, filename: &str) {
        match self.upload_document(bytes, title, filename).await {
            Ok(doc) => {
                let _ = self
                    .client
                    .send_message(
                        self.chat_jid(),
                        {
                            let mut m = wa::Message::default();
                            m.document_message = MessageField::some(doc);
                            m
                        },
                    )
                    .await;
            }
            Err(e) => self.reply(format!("Failed to upload document: {e}")).await,
        }
    }

    pub async fn send_sticker(&self, bytes: Vec<u8>) {
        match self.upload_sticker(bytes).await {
            Ok(st) => {
                let _ = self
                    .client
                    .send_message(
                        self.chat_jid(),
                        {
                            let mut m = wa::Message::default();
                            m.sticker_message = MessageField::some(st);
                            m
                        },
                    )
                    .await;
            }
            Err(e) => self.reply(format!("Failed to upload sticker: {e}")).await,
        }
    }

    pub async fn send_audio_sticker(
        &self,
        webp: Vec<u8>,
        audio: Vec<u8>,
        seconds: u32,
        mut width: u32,
        mut height: u32,
        animated: bool,
    ) -> Result<()> {
        let sticker_resp = self
            .client
            .upload(webp, MediaType::Image, UploadOptions::default())
            .await
            .map_err(|e| anyhow::anyhow!("{e}"))?;
        let audio_resp = self
            .client
            .upload(audio, MediaType::Audio, UploadOptions::default())
            .await
            .map_err(|e| anyhow::anyhow!("{e}"))?;

        if width == 0 || height == 0 {
            width = 512;
            height = 512;
        }
        let now = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .map(|d| d.as_secs() as i64)
            .unwrap_or(0);

        let mut sticker = wa::message::StickerMessage::default();
        sticker.url = Some(sticker_resp.url.clone());
        sticker.direct_path = Some(sticker_resp.direct_path.clone());
        sticker.media_key = Some(sticker_resp.media_key.to_vec());
        sticker.file_enc_sha256 = Some(sticker_resp.file_enc_sha256.to_vec());
        sticker.file_sha256 = Some(sticker_resp.file_sha256.to_vec());
        sticker.file_length = Some(sticker_resp.file_length);
        sticker.mimetype = Some("image/webp".to_string());
        sticker.height = Some(height);
        sticker.width = Some(width);
        sticker.media_key_timestamp = Some(now);
        sticker.is_animated = Some(animated);

        let _ = (audio_resp, seconds);
        let mut msg = wa::Message::default();
        msg.sticker_message = MessageField::some(sticker);
        self.client
            .send_message(self.chat_jid(), msg)
            .await
            .map_err(|e| anyhow::anyhow!("{e}"))?;
        Ok(())
    }

    pub async fn resend_message(&self, m: &wa::Message, prefix: &str) -> Result<()> {
        let m = unwrap_message(m);
        if let Some(conv) = &m.conversation {
            if !conv.is_empty() {
                self.send(format!("{prefix}{conv}")).await;
                return Ok(());
            }
        }
        if let Some(ext) = m.extended_text_message.as_option() {
            let txt = ext.text.as_deref().unwrap_or("");
            self.send(format!("{prefix}{txt}")).await;
            return Ok(());
        }
        if let Some(img) = m.image_message.as_option() {
            let data = self.download_media(img).await?;
            let cap = img.caption.as_deref().unwrap_or("");
            self.send_image(data, &format!("{prefix}{cap}")).await;
            return Ok(());
        }
        if let Some(vid) = m.video_message.as_option() {
            let data = self.download_media(vid).await?;
            let cap = vid.caption.as_deref().unwrap_or("");
            self.send_video(data, &format!("{prefix}{cap}")).await;
            return Ok(());
        }
        if let Some(aud) = m.audio_message.as_option() {
            let data = self.download_media(aud).await?;
            if !prefix.is_empty() {
                self.send(prefix).await;
            }
            self.send_audio(data).await;
            return Ok(());
        }
        if let Some(doc) = m.document_message.as_option() {
            let data = self.download_media(doc).await?;
            let filename = doc
                .file_name
                .as_deref()
                .filter(|s| !s.is_empty())
                .unwrap_or("document");
            let title = doc.title.as_deref().unwrap_or("");
            self.send_document(data, title, filename).await;
            return Ok(());
        }
        if let Some(st) = m.sticker_message.as_option() {
            let data = self.download_media(st).await?;
            self.send_sticker(data).await;
            return Ok(());
        }
        bail!("jenis pesan tidak didukung")
    }

    pub async fn send_interactive_html(&self, html_content: &str) -> Result<String> {
        let response_id = uuid::Uuid::new_v4().to_string();
        let payload = serde_json::json!({
            "response_id": response_id,
            "sections": [{
                "view_model": {
                    "primitive": {
                        "__typename": "GenAIaeacdsnwHtmlPrimitive",
                        "payload": html_content,
                        "trusted_sources": []
                    },
                    "__typename": "GenAISingleLayoutViewModel"
                }
            }]
        });
        let data = serde_json::to_vec(&payload).context("marshal interactive html")?;
        let mut sub = wa::AIRichResponseSubMessage::default();
        sub.message_type = Some(wa::AIRichResponseSubMessageType::AI_RICH_RESPONSE_TEXT);
        sub.message_text = Some("Game Center".to_string());

        let mut unified = wa::AIRichResponseUnifiedResponse::default();
        unified.data = Some(data);

        let mut bot_info = wa::ForwardedAIBotMessageInfo::default();
        bot_info.bot_jid = Some("867051314767696@bot".to_string());

        let mut ci = wa::ContextInfo::default();
        ci.forwarding_score = Some(1);
        ci.is_forwarded = Some(true);
        ci.forwarded_ai_bot_message_info = MessageField::some(bot_info);

        let mut rich = wa::AIRichResponseMessage::default();
        rich.message_type = Some(wa::AIRichResponseMessageType::AI_RICH_RESPONSE_TYPE_STANDARD);
        rich.submessages = vec![sub];
        rich.unified_response = MessageField::some(unified);
        rich.context_info = MessageField::some(ci);

        let mut inner_msg = wa::Message::default();
        inner_msg.rich_response_message = MessageField::some(rich);

        let mut fpm = wa::message::FutureProofMessage::default();
        fpm.message = MessageField::some(inner_msg);

        let mut msg = wa::Message::default();
        msg.bot_forwarded_message = MessageField::some(fpm);
        let options = SendOptions::default()
            .with_message_id(MessageId::new(&response_id).map_err(|e| anyhow::anyhow!("{e}"))?);
        let res = self
            .client
            .send(SendRequest::new(self.chat_jid(), msg).with_options(options))
            .await
            .map_err(|e| anyhow::anyhow!("{e}"))?;
        Ok(res.message_id.to_string())
    }
}

pub fn text_message(text: String, context_info: Option<wa::ContextInfo>) -> wa::Message {
    let mut ext = wa::message::ExtendedTextMessage::default();
    ext.text = Some(text);
    if let Some(ci) = context_info {
        ext.context_info = MessageField::some(ci);
    }
    let mut msg = wa::Message::default();
    msg.extended_text_message = MessageField::some(ext);
    msg
}

pub fn with_reply(info: &MessageInfo, raw_msg: &wa::Message) -> wa::ContextInfo {
    let mut ci = wa::ContextInfo::default();
    ci.stanza_id = Some(info.id.to_string());
    ci.participant = Some(info.source.sender.to_string());
    ci.quoted_message = MessageField::some(raw_msg.clone());
    ci
}

pub fn unwrap_message<'a>(mut m: &'a wa::Message) -> &'a wa::Message {
    loop {
        if let Some(inner) = m.device_sent_message.as_option().and_then(|d| d.message.as_option()) {
            m = inner;
        } else if let Some(inner) = m.ephemeral_message.as_option().and_then(|d| d.message.as_option()) {
            m = inner;
        } else if let Some(inner) = m.view_once_message.as_option().and_then(|d| d.message.as_option()) {
            m = inner;
        } else if let Some(inner) = m.view_once_message_v2.as_option().and_then(|d| d.message.as_option()) {
            m = inner;
        } else if let Some(inner) = m
            .view_once_message_v2_extension
            .as_option()
            .and_then(|d| d.message.as_option())
        {
            m = inner;
        } else if let Some(inner) = m
            .document_with_caption_message
            .as_option()
            .and_then(|d| d.message.as_option())
        {
            m = inner;
        } else if let Some(inner) = m.edited_message.as_option().and_then(|d| d.message.as_option()) {
            m = inner;
        } else {
            return m;
        }
    }
}

pub fn message_text(m: &wa::Message) -> &str {
    let m = unwrap_message(m);
    if let Some(c) = m.conversation.as_deref() {
        if !c.is_empty() {
            return c;
        }
    }
    if let Some(t) = m
        .extended_text_message
        .as_option()
        .and_then(|x| x.text.as_deref())
    {
        if !t.is_empty() {
            return t;
        }
    }
    if let Some(c) = m
        .image_message
        .as_option()
        .and_then(|x| x.caption.as_deref())
    {
        if !c.is_empty() {
            return c;
        }
    }
    if let Some(c) = m
        .video_message
        .as_option()
        .and_then(|x| x.caption.as_deref())
    {
        if !c.is_empty() {
            return c;
        }
    }
    if let Some(c) = m
        .document_message
        .as_option()
        .and_then(|x| x.caption.as_deref())
    {
        if !c.is_empty() {
            return c;
        }
    }
    ""
}

pub fn get_context_info(m: &wa::Message) -> Option<&wa::ContextInfo> {
    let m = unwrap_message(m);
    if let Some(ci) = m
        .extended_text_message
        .as_option()
        .and_then(|x| x.context_info.as_option())
    {
        return Some(ci);
    }
    if let Some(ci) = m
        .image_message
        .as_option()
        .and_then(|x| x.context_info.as_option())
    {
        return Some(ci);
    }
    if let Some(ci) = m
        .video_message
        .as_option()
        .and_then(|x| x.context_info.as_option())
    {
        return Some(ci);
    }
    if let Some(ci) = m
        .document_message
        .as_option()
        .and_then(|x| x.context_info.as_option())
    {
        return Some(ci);
    }
    if let Some(ci) = m
        .audio_message
        .as_option()
        .and_then(|x| x.context_info.as_option())
    {
        return Some(ci);
    }
    if let Some(ci) = m
        .sticker_message
        .as_option()
        .and_then(|x| x.context_info.as_option())
    {
        return Some(ci);
    }
    None
}

pub fn get_quoted_message(m: &wa::Message) -> Option<&wa::Message> {
    get_context_info(m)
        .and_then(|ci| ci.quoted_message.as_option())
        .map(unwrap_message)
}

pub fn get_quoted_stanza_id(m: &wa::Message) -> Option<&str> {
    get_context_info(m)
        .and_then(|ci| ci.stanza_id.as_deref())
        .filter(|s| !s.is_empty())
}

pub fn parse_jid(raw: &str) -> Option<Jid> {
    let trimmed = raw.trim().trim_start_matches('+');
    if trimmed.is_empty() {
        return None;
    }
    if !trimmed.contains('@') {
        return Jid::from_str(&format!("{trimmed}@s.whatsapp.net")).ok();
    }
    let jid = Jid::from_str(trimmed).ok()?;
    if jid.user.is_empty() {
        return None;
    }
    Some(jid)
}

pub fn split_identities(primary: &Jid, alt: Option<&Jid>) -> (String, String) {
    let p = primary.to_non_ad();
    let a = alt.map(|j| j.to_non_ad());
    if p.server == Server::Lid {
        (
            a.map(|j| j.to_string()).unwrap_or_default(),
            p.to_string(),
        )
    } else {
        (
            p.to_string(),
            a.map(|j| j.to_string()).unwrap_or_default(),
        )
    }
}

pub fn detect_mime(bytes: &[u8]) -> String {
    infer::get(bytes)
        .map(|t| t.mime_type().to_string())
        .unwrap_or_else(|| "application/octet-stream".to_string())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_parse_jid_and_text_unwrap() {
        let j = parse_jid("+628123456").unwrap();
        assert_eq!(j.to_string(), "628123456@s.whatsapp.net");
        let g = parse_jid("1203630@g.us").unwrap();
        assert_eq!(g.to_string(), "1203630@g.us");

        let mut inner = wa::Message::default();
        inner.conversation = Some("hello".into());
        let mut fpm = wa::message::FutureProofMessage::default();
        fpm.message = MessageField::some(inner);
        let mut wrapped = wa::Message::default();
        wrapped.view_once_message = MessageField::some(fpm);
        assert_eq!(message_text(&wrapped), "hello");
    }
}
