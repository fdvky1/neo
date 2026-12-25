use anyhow::{Result, bail};
use base64::Engine;
use serde::Serialize;
use sha2::{Digest, Sha256};

#[derive(Serialize)]
struct StickerMetadata<'a> {
    #[serde(rename = "sticker-pack-id")]
    pack_id: &'a str,
    #[serde(rename = "sticker-pack-name")]
    name: &'a str,
    #[serde(rename = "sticker-pack-publisher")]
    publisher: &'a str,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    emojis: Vec<&'a str>,
    #[serde(rename = "sound-sha256", skip_serializing_if = "Option::is_none")]
    sound_sha: Option<&'a str>,
}

fn create_metadata_bytes(pack_name: &str, publisher: &str, sound_sha: Option<&str>) -> Result<Vec<u8>> {
    let emoji = if sound_sha.is_some() { "🔊" } else { "😀" };
    let obj = StickerMetadata {
        pack_id: "com.wa.bot.sticker",
        name: pack_name,
        publisher,
        emojis: vec![emoji],
        sound_sha,
    };
    let json = serde_json::to_vec(&obj)?;
    let mut header: Vec<u8> = vec![
        0x49, 0x49, 0x2A, 0x00, 0x08, 0x00, 0x00, 0x00,
        0x01, 0x00, 0x41, 0x57, 0x07, 0x00, 0x00, 0x00,
        0x00, 0x00, 0x16, 0x00, 0x00, 0x00,
    ];
    let len_bytes = (json.len() as u32).to_le_bytes();
    header[14..18].copy_from_slice(&len_bytes);
    header.extend_from_slice(&json);
    Ok(header)
}

/// Injects WhatsApp sticker EXIF metadata into raw WebP RIFF bytes.
pub fn inject_exif(webp_data: &[u8], pack_name: &str, publisher: &str) -> Result<Vec<u8>> {
    inject_exif_inner(webp_data, pack_name, publisher, None)
}

/// Injects WhatsApp sound-sticker EXIF metadata (including audio SHA-256) into WebP bytes.
pub fn inject_sound_exif(
    webp_data: &[u8],
    pack_name: &str,
    publisher: &str,
    audio: &[u8],
) -> Result<Vec<u8>> {
    let digest = Sha256::digest(audio);
    let b64 = base64::engine::general_purpose::STANDARD.encode(digest);
    inject_exif_inner(webp_data, pack_name, publisher, Some(&b64))
}

fn inject_exif_inner(
    webp_data: &[u8],
    pack_name: &str,
    publisher: &str,
    sound_sha: Option<&str>,
) -> Result<Vec<u8>> {
    if webp_data.len() < 12 || &webp_data[0..4] != b"RIFF" || &webp_data[8..12] != b"WEBP" {
        bail!("not a valid WEBP file");
    }

    let mut width: u32 = 512;
    let mut height: u32 = 512;
    let mut has_vp8x = false;
    let mut vp8x_bytes = [0u8; 10];
    let mut chunks: Vec<&[u8]> = Vec::new();

    let mut offset = 12usize;
    while offset + 8 <= webp_data.len() {
        let chunk_id = &webp_data[offset..offset + 4];
        let chunk_size = u32::from_le_bytes(webp_data[offset + 4..offset + 8].try_into().unwrap()) as usize;
        let padded_size = if chunk_size % 2 != 0 {
            chunk_size + 1
        } else {
            chunk_size
        };
        if offset + 8 + padded_size > webp_data.len() {
            break;
        }
        let chunk_data = &webp_data[offset + 8..offset + 8 + padded_size];

        match chunk_id {
            b"VP8X" if chunk_data.len() >= 10 => {
                has_vp8x = true;
                vp8x_bytes.copy_from_slice(&chunk_data[0..10]);
                width = u32::from_le_bytes([chunk_data[4], chunk_data[5], chunk_data[6], 0]) + 1;
                height = u32::from_le_bytes([chunk_data[7], chunk_data[8], chunk_data[9], 0]) + 1;
            }
            b"VP8 " => {
                if !has_vp8x && chunk_data.len() >= 10 {
                    let w = (chunk_data[6] as u32) | ((chunk_data[7] as u32) << 8);
                    let h = (chunk_data[8] as u32) | ((chunk_data[9] as u32) << 8);
                    width = w & 0x3FFF;
                    height = h & 0x3FFF;
                }
                chunks.push(&webp_data[offset..offset + 8 + padded_size]);
            }
            b"VP8L" => {
                if !has_vp8x && chunk_data.len() >= 5 {
                    let b0 = chunk_data[1] as u32;
                    let b1 = chunk_data[2] as u32;
                    let b2 = chunk_data[3] as u32;
                    let b3 = chunk_data[4] as u32;
                    width = 1 + (((b1 & 0x3F) << 8) | b0);
                    height = 1 + (((b3 & 0x0F) << 10) | (b2 << 2) | ((b1 & 0xC0) >> 6));
                }
                chunks.push(&webp_data[offset..offset + 8 + padded_size]);
            }
            b"EXIF" => {}
            _ => {
                chunks.push(&webp_data[offset..offset + 8 + padded_size]);
            }
        }
        offset += 8 + padded_size;
    }

    let exif_meta = create_metadata_bytes(pack_name, publisher, sound_sha)?;

    if !has_vp8x {
        vp8x_bytes = [0u8; 10];
        vp8x_bytes[0] = 0x08; // EXIF bit
        let w = width.saturating_sub(1);
        let h = height.saturating_sub(1);
        vp8x_bytes[4] = (w & 0xFF) as u8;
        vp8x_bytes[5] = ((w >> 8) & 0xFF) as u8;
        vp8x_bytes[6] = ((w >> 16) & 0xFF) as u8;
        vp8x_bytes[7] = (h & 0xFF) as u8;
        vp8x_bytes[8] = ((h >> 8) & 0xFF) as u8;
        vp8x_bytes[9] = ((h >> 16) & 0xFF) as u8;
    } else {
        vp8x_bytes[0] |= 0x08;
    }

    let mut out = Vec::with_capacity(webp_data.len() + exif_meta.len() + 32);
    out.extend_from_slice(b"RIFF");
    out.extend_from_slice(&[0u8; 4]);
    out.extend_from_slice(b"WEBP");

    out.extend_from_slice(b"VP8X");
    out.extend_from_slice(&10u32.to_le_bytes());
    out.extend_from_slice(&vp8x_bytes);

    for c in chunks {
        out.extend_from_slice(c);
    }

    out.extend_from_slice(b"EXIF");
    out.extend_from_slice(&(exif_meta.len() as u32).to_le_bytes());
    out.extend_from_slice(&exif_meta);
    if exif_meta.len() % 2 != 0 {
        out.push(0);
    }

    let total_size = (out.len() - 8) as u32;
    out[4..8].copy_from_slice(&total_size.to_le_bytes());
    Ok(out)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn minimal_webp() -> Vec<u8> {
        let img = image::RgbaImage::from_pixel(16, 16, image::Rgba([255, 0, 0, 255]));
        let mut buf = std::io::Cursor::new(Vec::new());
        img.write_to(&mut buf, image::ImageFormat::WebP).unwrap();
        buf.into_inner()
    }

    #[test]
    fn test_inject_exif_valid_webp() {
        let raw = minimal_webp();
        let with_exif = inject_exif(&raw, "MyPack", "Neo").unwrap();
        assert_eq!(&with_exif[0..4], b"RIFF");
        assert_eq!(&with_exif[8..12], b"WEBP");
        assert_eq!(&with_exif[12..16], b"VP8X");
        assert!(with_exif.windows(4).any(|w| w == b"EXIF"));
        assert!(with_exif.windows(6).any(|w| w == b"MyPack"));
    }

    #[test]
    fn test_inject_sound_exif() {
        let raw = minimal_webp();
        let with_sound = inject_sound_exif(&raw, "Pack", "Bot", b"fake-ogg").unwrap();
        assert!(with_sound.windows(12).any(|w| w == b"sound-sha256"));
    }
}
