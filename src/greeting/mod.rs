pub mod render;

use std::sync::{Arc, OnceLock};
use std::time::Duration;

use tokio::sync::Semaphore;
use tracing::warn;
use whatsapp_rust::prelude::*;
use whatsapp_rust::waproto::protobuf::MessageField;
use whatsapp_rust::upload::UploadOptions;
use whatsapp_rust::wacore::download::MediaType;
use whatsapp_rust::wacore::stanza::groups::GroupNotificationAction;
use whatsapp_rust::waproto::whatsapp as wa;
use whatsapp_rust::{ProfilePictureLookup, ProfilePictureRequest, ProfilePictureTarget, ProfilePictureType};

use crate::context::text_message;
use crate::database::Database;
use crate::greeting::render::{CANVAS_HEIGHT, CANVAS_WIDTH, GreetingKind, RenderOptions};

pub const DEFAULT_WELCOME_TEXT: &str = "Halo @%number%, selamat datang di *%subject%*! 👋";
pub const DEFAULT_LEAVE_TEXT: &str = "Selamat jalan @%number% 👋";

const MAX_CAPTION_CHARS: usize = 1000;
const MAX_AVATAR_BYTES: usize = 5 << 20;

static GREETING_SEM: OnceLock<Semaphore> = OnceLock::new();
static AVATAR_HTTP: OnceLock<reqwest::Client> = OnceLock::new();

fn semaphore() -> &'static Semaphore {
    GREETING_SEM.get_or_init(|| Semaphore::new(2))
}

fn avatar_http() -> &'static reqwest::Client {
    AVATAR_HTTP.get_or_init(|| {
        reqwest::Client::builder()
            .timeout(Duration::from_secs(8))
            .build()
            .expect("avatar http client")
    })
}

pub async fn handle_group_update(
    client: Arc<Client>,
    db: Database,
    group_jid: Jid,
    action: &GroupNotificationAction,
) {
    let (kind, participants) = match action {
        GroupNotificationAction::Add { participants, .. } => (GreetingKind::Welcome, participants),
        GroupNotificationAction::Remove { participants, .. } => (GreetingKind::Leave, participants),
        _ => return,
    };

    if participants.is_empty() {
        return;
    }

    let _permit = match semaphore().acquire().await {
        Ok(p) => p,
        Err(_) => return,
    };

    let group_str = group_jid.to_string();
    let cfg = db.load_greeting(&group_str);
    let enabled = match kind {
        GreetingKind::Welcome => cfg.welcome,
        GreetingKind::Leave => cfg.leave,
    };
    if !enabled {
        return;
    }

    let (group_name, member_count) = group_details(&client, &db, &group_jid).await;
    let raw_text = match kind {
        GreetingKind::Welcome => &cfg.welcome_text,
        GreetingKind::Leave => &cfg.leave_text,
    };

    for p in participants {
        let participant = p.jid.to_non_ad();
        let resolved = p
            .phone_number
            .as_ref()
            .map(|pn| pn.to_non_ad())
            .unwrap_or_else(|| participant.clone());
        let number = resolved.user.clone();
        let mention_jid = resolved.clone();

        let mut user_name = db.lookup_user_push_name(&resolved.to_string(), &participant.to_string());
        if user_name.is_empty() {
            user_name = number.to_string();
        }

        let mut text = expand(raw_text, &number, &group_name, kind);
        if text.chars().count() > MAX_CAPTION_CHARS {
            text = text.chars().take(MAX_CAPTION_CHARS).collect();
        }

        let avatar = fetch_profile_picture(&client, ProfilePictureTarget::Contact(&participant)).await;
        let group_icon = fetch_profile_picture(&client, ProfilePictureTarget::Group(&group_jid)).await;

        let card_res = tokio::task::spawn_blocking({
            let user_name = user_name.clone();
            let group_name = group_name.clone();
            move || {
                render::render(RenderOptions {
                    kind,
                    user_name: &user_name,
                    group_name: &group_name,
                    member_count,
                    avatar: avatar.as_deref(),
                    group_icon: group_icon.as_deref(),
                })
            }
        })
        .await;

        let card = match card_res {
            Ok(Ok(bytes)) => bytes,
            Ok(Err(e)) => {
                warn!("greeting: render {:?} for {}: {}", kind, participant, e);
                let _ = client
                    .send_message(&group_jid, text_message(text, None))
                    .await;
                continue;
            }
            Err(e) => {
                warn!("greeting: join error: {}", e);
                let _ = client
                    .send_message(&group_jid, text_message(text, None))
                    .await;
                continue;
            }
        };

        let uploaded = match client
            .upload(card, MediaType::Image, UploadOptions::default())
            .await
        {
            Ok(resp) => resp,
            Err(e) => {
                warn!("greeting: upload {:?} for {}: {}", kind, participant, e);
                let _ = client
                    .send_message(&group_jid, text_message(text, None))
                    .await;
                continue;
            }
        };

        let mut ci = wa::ContextInfo::default();
        ci.mentioned_jid = vec![mention_jid.to_string()];
        let mut img = wa::message::ImageMessage::default();
        img.caption = Some(text);
        img.mimetype = Some("image/jpeg".to_string());
        img.url = Some(uploaded.url.clone());
        img.direct_path = Some(uploaded.direct_path.clone());
        img.media_key = Some(uploaded.media_key.to_vec());
        img.file_enc_sha256 = Some(uploaded.file_enc_sha256.to_vec());
        img.file_sha256 = Some(uploaded.file_sha256.to_vec());
        img.file_length = Some(uploaded.file_length);
        img.width = Some(CANVAS_WIDTH);
        img.height = Some(CANVAS_HEIGHT);
        img.context_info = MessageField::some(ci);
        let mut msg = wa::Message::default();
        msg.image_message = MessageField::some(img);

        if let Err(e) = client.send_message(&group_jid, msg).await {
            warn!("greeting: send {:?} for {}: {}", kind, participant, e);
        }
    }
}

async fn group_details(client: &Client, db: &Database, group_jid: &Jid) -> (String, usize) {
    let mut name = String::new();
    let mut count = 0usize;
    if let Ok(Ok(meta)) = tokio::time::timeout(
        Duration::from_secs(8),
        client.groups().fetch_metadata(group_jid),
    )
    .await
    {
        if let Some(subj) = meta.subject.filter(|s| !s.is_empty()) {
            name = subj;
        }
        count = meta.participants.len();
    }
    if name.is_empty() {
        name = db.load_group_name(&group_jid.to_string());
    }
    (name, count)
}

pub fn expand(raw: &str, number: &str, group_name: &str, kind: GreetingKind) -> String {
    let template = if raw.trim().is_empty() {
        match kind {
            GreetingKind::Leave => DEFAULT_LEAVE_TEXT,
            GreetingKind::Welcome => DEFAULT_WELCOME_TEXT,
        }
    } else {
        raw
    };
    template
        .replace("@%number%", &format!("@{number}"))
        .replace("%number%", number)
        .replace("%user%", number)
        .replace("%subject%", group_name)
}

async fn fetch_profile_picture(
    client: &Client,
    target: ProfilePictureTarget<'_>,
) -> Option<Vec<u8>> {
    let req = ProfilePictureRequest::new(target, ProfilePictureType::Full);
    let lookup = tokio::time::timeout(Duration::from_secs(8), client.pictures().lookup(req))
        .await
        .ok()?
        .ok()?;
    let url = match lookup {
        ProfilePictureLookup::Found(pic) if !pic.url.is_empty() => pic.url,
        _ => return None,
    };
    let resp = avatar_http().get(url).send().await.ok()?;
    if !resp.status().is_success() {
        return None;
    }
    let bytes = resp.bytes().await.ok()?;
    if bytes.len() > MAX_AVATAR_BYTES {
        return None;
    }
    Some(bytes.to_vec())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_expand_placeholders() {
        assert_eq!(
            expand("", "62812", "Grup Test", GreetingKind::Welcome),
            "Halo @62812, selamat datang di *Grup Test*! 👋"
        );
        assert_eq!(
            expand("Bye %user% dari %subject%", "62812", "Grup Test", GreetingKind::Leave),
            "Bye 62812 dari Grup Test"
        );
    }
}
