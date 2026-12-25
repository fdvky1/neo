use std::io::{Cursor, Write};
use std::process::{Command, Stdio};

use anyhow::{Context, Result, bail};
use image::imageops::{self, FilterType};
use image::{DynamicImage, ImageFormat, Rgb, RgbImage, Rgba, RgbaImage};

/// WhatsApp sticker size limit (1 MB).
pub const MAX_STICKER_SIZE: usize = 1_000_000;

fn run_ffmpeg(input: &[u8], args: &[&str]) -> Result<Vec<u8>> {
    let mut cmd = Command::new("ffmpeg");
    cmd.args(["-hide_banner", "-loglevel", "error", "-i", "pipe:0"])
        .args(args)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());

    let mut child = cmd.spawn().context("failed to spawn ffmpeg")?;
    if let Some(mut stdin) = child.stdin.take() {
        stdin.write_all(input).context("failed to write ffmpeg stdin")?;
    }
    let output = child.wait_with_output().context("failed waiting for ffmpeg")?;
    if !output.status.success() {
        bail!(
            "ffmpeg failed ({}): {}",
            output.status,
            String::from_utf8_lossy(&output.stderr)
        );
    }
    Ok(output.stdout)
}

/// Resizes an image to fit inside a 512x512 transparent WebP canvas (contain).
pub fn convert_image_to_webp(img_data: &[u8]) -> Result<Vec<u8>> {
    let img = image::load_from_memory(img_data).context("failed to load image")?;
    let resized = img.resize(512, 512, FilterType::Lanczos3).to_rgba8();

    let mut canvas = RgbaImage::from_pixel(512, 512, Rgba([0, 0, 0, 0]));
    let x = ((512 - resized.width()) / 2) as i64;
    let y = ((512 - resized.height()) / 2) as i64;
    imageops::overlay(&mut canvas, &resized, x, y);

    let mut out = Cursor::new(Vec::new());
    DynamicImage::ImageRgba8(canvas)
        .write_to(&mut out, ImageFormat::WebP)
        .context("failed to encode webp")?;
    Ok(out.into_inner())
}

/// Center-crops and flattens an uploaded image into a 640x640 JPEG for WhatsApp profile photos.
pub fn convert_to_profile_jpeg(img_data: &[u8]) -> Result<Vec<u8>> {
    let img = image::load_from_memory(img_data).context("load profile photo")?;
    let squared = img.resize_to_fill(640, 640, FilterType::Lanczos3).to_rgba8();

    let mut flat = RgbImage::from_pixel(640, 640, Rgb([255, 255, 255]));
    for (x, y, px) in squared.enumerate_pixels() {
        let a = px[3] as f32 / 255.0;
        let inv = 1.0 - a;
        let r = (px[0] as f32 * a + 255.0 * inv).round() as u8;
        let g = (px[1] as f32 * a + 255.0 * inv).round() as u8;
        let b = (px[2] as f32 * a + 255.0 * inv).round() as u8;
        flat.put_pixel(x, y, Rgb([r, g, b]));
    }

    let mut out = Cursor::new(Vec::new());
    let mut enc = image::codecs::jpeg::JpegEncoder::new_with_quality(&mut out, 90);
    enc.encode_image(&DynamicImage::ImageRgb8(flat))
        .context("export profile photo")?;
    Ok(out.into_inner())
}

/// Extracts audio as MP3 via ffmpeg.
pub fn convert_to_mp3(input: &[u8]) -> Result<Vec<u8>> {
    run_ffmpeg(
        input,
        &["-vn", "-c:a", "libmp3lame", "-q:a", "2", "-f", "mp3", "pipe:1"],
    )
    .context("mp3 convert")
}

/// Converts audio/video to 15s max mono 48kHz Opus OGG and probes duration in seconds.
pub fn convert_audio_to_ogg(audio_data: &[u8]) -> Result<(Vec<u8>, u32)> {
    let ogg = run_ffmpeg(
        audio_data,
        &[
            "-vn", "-ac", "1", "-ar", "48000", "-t", "15", "-c:a", "libopus", "-b:a", "32k", "-f",
            "ogg", "pipe:1",
        ],
    )
    .context("audio convert")?;

    let tmp_path = std::env::temp_dir().join(format!("audio-sticker-{}.ogg", uuid::Uuid::new_v4()));
    std::fs::write(&tmp_path, &ogg).context("write audio probe file")?;

    let probe = Command::new("ffprobe")
        .args([
            "-v",
            "error",
            "-show_entries",
            "format=duration",
            "-of",
            "default=noprint_wrappers=1:nokey=1",
        ])
        .arg(&tmp_path)
        .output();
    let _ = std::fs::remove_file(&tmp_path);

    let probe = probe.context("ffprobe audio duration failed")?;
    if !probe.status.success() {
        bail!("ffprobe audio duration failed");
    }
    let dur_str = String::from_utf8_lossy(&probe.stdout);
    let secs: f64 = dur_str
        .trim()
        .parse()
        .with_context(|| format!("invalid audio duration {:?}", dur_str.trim()))?;
    if secs <= 0.0 {
        bail!("invalid audio duration {:?}", dur_str.trim());
    }
    Ok((ogg, (secs + 0.5) as u32))
}

/// Converts video into an animated 512x512 WebP sticker under 1 MB.
pub fn convert_video_to_webp(vid_data: &[u8]) -> Result<Vec<u8>> {
    for q in [65, 30, 20, 10, 0] {
        let q_str = q.to_string();
        let out = run_ffmpeg(
            vid_data,
            &[
                "-y",
                "-threads",
                "0",
                "-ss",
                "00:00:00",
                "-t",
                "00:00:15",
                "-vcodec",
                "libwebp",
                "-vf",
                "fps=10,scale=512:512:flags=bicubic:force_original_aspect_ratio=increase,crop=512:512,setsar=1",
                "-compression_level",
                "2",
                "-q:v",
                &q_str,
                "-loop",
                "0",
                "-an",
                "-f",
                "webp",
                "pipe:1",
            ],
        )?;
        if out.len() <= MAX_STICKER_SIZE {
            return Ok(out);
        }
    }
    bail!("video is too detailed for a sticker under 1 MB")
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_image_to_webp_and_profile_jpeg() {
        let img = RgbImage::from_pixel(200, 100, Rgb([10, 120, 220]));
        let mut png = Cursor::new(Vec::new());
        DynamicImage::ImageRgb8(img)
            .write_to(&mut png, ImageFormat::Png)
            .unwrap();
        let bytes = png.into_inner();

        let webp = convert_image_to_webp(&bytes).unwrap();
        assert_eq!(&webp[0..4], b"RIFF");
        assert_eq!(&webp[8..12], b"WEBP");

        let jpeg = convert_to_profile_jpeg(&bytes).unwrap();
        let decoded = image::load_from_memory(&jpeg).unwrap();
        assert_eq!(decoded.width(), 640);
        assert_eq!(decoded.height(), 640);
    }
}
