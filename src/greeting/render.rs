use std::io::Cursor;
use std::sync::OnceLock;

use ab_glyph::{Font, FontRef, PxScale, ScaleFont};
use anyhow::{Context, Result};
use image::imageops::FilterType;
use image::{DynamicImage, Rgba, RgbaImage};

pub const CANVAS_WIDTH: u32 = 1024;
pub const CANVAS_HEIGHT: u32 = 450;

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum GreetingKind {
    Welcome,
    Leave,
}

pub struct RenderOptions<'a> {
    pub kind: GreetingKind,
    pub user_name: &'a str,
    pub group_name: &'a str,
    pub member_count: usize,
    pub avatar: Option<&'a [u8]>,
    pub group_icon: Option<&'a [u8]>,
}

static WELCOME_BG_BYTES: &[u8] = include_bytes!("../../assets/welcome.jpg");
static LEAVE_BG_BYTES: &[u8] = include_bytes!("../../assets/leave.jpg");
static AVATAR_FALLBACK_BYTES: &[u8] = include_bytes!("../../assets/avatar.png");
pub static BOLD_FONT_BYTES: &[u8] = include_bytes!("../../assets/DMSans-Bold.ttf");

struct Assets {
    welcome_bg: RgbaImage,
    leave_bg: RgbaImage,
    fallback_avatar: DynamicImage,
}

static ASSETS: OnceLock<Assets> = OnceLock::new();

fn load_assets() -> &'static Assets {
    ASSETS.get_or_init(|| {
        let welcome_bg = image::load_from_memory(WELCOME_BG_BYTES)
            .expect("decode embedded welcome.jpg")
            .resize_exact(CANVAS_WIDTH, CANVAS_HEIGHT, FilterType::Lanczos3)
            .to_rgba8();
        let leave_bg = image::load_from_memory(LEAVE_BG_BYTES)
            .expect("decode embedded leave.jpg")
            .resize_exact(CANVAS_WIDTH, CANVAS_HEIGHT, FilterType::Lanczos3)
            .to_rgba8();
        let fallback_avatar =
            image::load_from_memory(AVATAR_FALLBACK_BYTES).expect("decode embedded avatar.png");
        Assets {
            welcome_bg,
            leave_bg,
            fallback_avatar,
        }
    })
}

pub fn render(opts: RenderOptions<'_>) -> Result<Vec<u8>> {
    let assets = load_assets();
    let font = FontRef::try_from_slice(BOLD_FONT_BYTES).context("parse embedded font")?;

    let mut canvas = match opts.kind {
        GreetingKind::Welcome => assets.welcome_bg.clone(),
        GreetingKind::Leave => assets.leave_bg.clone(),
    };

    let avatar = opts
        .avatar
        .and_then(|b| image::load_from_memory(b).ok())
        .unwrap_or_else(|| assets.fallback_avatar.clone());
    let group_icon = opts
        .group_icon
        .and_then(|b| image::load_from_memory(b).ok())
        .unwrap_or_else(|| assets.fallback_avatar.clone());

    // Member avatar: orange ring, left side.
    draw_avatar(&mut canvas, &avatar, 180, 160, 106, 10, Rgba([0xff, 0xa2, 0x00, 0xff]));
    // Group icon: dark ring, right side.
    draw_avatar(&mut canvas, &group_icon, 874, 250, 80, 8, Rgba([0x23, 0x27, 0x2a, 0xff]));

    let white = Rgba([255, 255, 255, 255]);
    draw_centered(&mut canvas, &font, 36.0, white, opts.user_name, 180, 398, 330.0);
    draw_centered(&mut canvas, &font, 36.0, white, opts.group_name, 799, 406, 330.0);
    let members = format!("-{} anggota", opts.member_count);
    draw_left(&mut canvas, &font, 22.0, white, &members, 90, 435);

    let rgb = DynamicImage::ImageRgba8(canvas).to_rgb8();
    let mut out = Cursor::new(Vec::new());
    let mut enc = image::codecs::jpeg::JpegEncoder::new_with_quality(&mut out, 88);
    enc.encode_image(&DynamicImage::ImageRgb8(rgb))
        .context("encode greeting card")?;
    Ok(out.into_inner())
}

fn draw_avatar(
    dst: &mut RgbaImage,
    src: &DynamicImage,
    cx: i32,
    cy: i32,
    radius: i32,
    ring: i32,
    ring_color: Rgba<u8>,
) {
    fill_circle(dst, cx, cy, radius + ring, ring_color);
    let diameter = (radius * 2) as u32;
    let scaled = src
        .resize_to_fill(diameter, diameter, FilterType::Lanczos3)
        .to_rgba8();

    let r = radius as f64;
    let center = diameter as f64 / 2.0;
    for y in 0..diameter {
        for x in 0..diameter {
            let cov = circle_coverage(x as f64 + 0.5 - center, y as f64 + 0.5 - center, r);
            if cov <= 0.0 {
                continue;
            }
            let dx = cx - radius + x as i32;
            let dy = cy - radius + y as i32;
            if dx >= 0 && dy >= 0 && (dx as u32) < dst.width() && (dy as u32) < dst.height() {
                let px = *scaled.get_pixel(x, y);
                blend_pixel(dst, dx as u32, dy as u32, px, cov);
            }
        }
    }
}

fn fill_circle(dst: &mut RgbaImage, cx: i32, cy: i32, radius: i32, color: Rgba<u8>) {
    let r = radius as f64;
    let y0 = (cy - radius - 1).max(0);
    let y1 = (cy + radius + 1).min(dst.height() as i32 - 1);
    let x0 = (cx - radius - 1).max(0);
    let x1 = (cx + radius + 1).min(dst.width() as i32 - 1);
    for y in y0..=y1 {
        for x in x0..=x1 {
            let cov = circle_coverage(x as f64 + 0.5 - cx as f64, y as f64 + 0.5 - cy as f64, r);
            if cov > 0.0 {
                blend_pixel(dst, x as u32, y as u32, color, cov);
            }
        }
    }
}

fn circle_coverage(dx: f64, dy: f64, r: f64) -> f64 {
    let d2 = dx * dx + dy * dy;
    let r2 = r * r;
    if d2 >= r2 + 2.0 * r {
        return 0.0;
    }
    if d2 > r2 - 2.0 * r {
        return (r - d2.sqrt() + 0.5).clamp(0.0, 1.0);
    }
    1.0
}

pub fn blend_pixel(dst: &mut RgbaImage, x: u32, y: u32, c: Rgba<u8>, coverage: f64) {
    let p = dst.get_pixel_mut(x, y);
    let a = coverage * (c[3] as f64 / 255.0);
    let inv = 1.0 - a;
    p[0] = (p[0] as f64 * inv + c[0] as f64 * a).round() as u8;
    p[1] = (p[1] as f64 * inv + c[1] as f64 * a).round() as u8;
    p[2] = (p[2] as f64 * inv + c[2] as f64 * a).round() as u8;
    p[3] = (p[3] as f64 * inv + c[3] as f64 * a).round() as u8;
}

pub fn measure_text(font: &FontRef<'_>, size: f32, text: &str) -> f32 {
    let scaled = font.as_scaled(PxScale::from(size));
    let mut width = 0.0f32;
    let mut prev = None;
    for ch in text.chars() {
        let gid = scaled.glyph_id(ch);
        if let Some(p) = prev {
            width += scaled.kern(p, gid);
        }
        width += scaled.h_advance(gid);
        prev = Some(gid);
    }
    width
}

pub fn draw_text_line(
    dst: &mut RgbaImage,
    font: &FontRef<'_>,
    size: f32,
    color: Rgba<u8>,
    text: &str,
    x: f32,
    baseline_y: f32,
) {
    let scaled = font.as_scaled(PxScale::from(size));
    let mut cursor_x = x;
    let mut prev = None;
    for ch in text.chars() {
        let gid = scaled.glyph_id(ch);
        if let Some(p) = prev {
            cursor_x += scaled.kern(p, gid);
        }
        let glyph = gid.with_scale_and_position(PxScale::from(size), ab_glyph::point(cursor_x, baseline_y));
        if let Some(outlined) = font.outline_glyph(glyph) {
            let bounds = outlined.px_bounds();
            outlined.draw(|gx, gy, cov| {
                let px = bounds.min.x as i32 + gx as i32;
                let py = bounds.min.y as i32 + gy as i32;
                if px >= 0 && py >= 0 && (px as u32) < dst.width() && (py as u32) < dst.height() && cov > 0.0 {
                    blend_pixel(dst, px as u32, py as u32, color, cov as f64);
                }
            });
        }
        cursor_x += scaled.h_advance(gid);
        prev = Some(gid);
    }
}

fn one_line(s: &str) -> String {
    s.replace('\n', " ")
        .split_whitespace()
        .collect::<Vec<_>>()
        .join(" ")
}

fn truncate_to_width(font: &FontRef<'_>, size: f32, text: &str, max_width: f32) -> String {
    if measure_text(font, size, text) <= max_width {
        return text.to_string();
    }
    let ellipsis = "…";
    let mut out = String::new();
    for ch in text.chars() {
        let mut next = out.clone();
        next.push(ch);
        next.push_str(ellipsis);
        if measure_text(font, size, &next) > max_width {
            break;
        }
        out.push(ch);
    }
    out.push_str(ellipsis);
    out
}

fn draw_centered(
    dst: &mut RgbaImage,
    font: &FontRef<'_>,
    size: f32,
    color: Rgba<u8>,
    text: &str,
    center_x: i32,
    baseline_y: i32,
    max_width: f32,
) {
    let clean = one_line(text);
    if clean.is_empty() {
        return;
    }
    let truncated = truncate_to_width(font, size, &clean, max_width);
    let w = measure_text(font, size, &truncated);
    draw_text_line(
        dst,
        font,
        size,
        color,
        &truncated,
        center_x as f32 - w / 2.0,
        baseline_y as f32,
    );
}

fn draw_left(
    dst: &mut RgbaImage,
    font: &FontRef<'_>,
    size: f32,
    color: Rgba<u8>,
    text: &str,
    x: i32,
    baseline_y: i32,
) {
    let clean = one_line(text);
    if clean.is_empty() {
        return;
    }
    draw_text_line(dst, font, size, color, &clean, x as f32, baseline_y as f32);
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_render_welcome_and_leave() {
        let welcome = render(RenderOptions {
            kind: GreetingKind::Welcome,
            user_name: "Tederby",
            group_name: "Grup Rust Indonesia",
            member_count: 42,
            avatar: None,
            group_icon: None,
        })
        .unwrap();
        let img = image::load_from_memory(&welcome).unwrap();
        assert_eq!(img.width(), CANVAS_WIDTH);
        assert_eq!(img.height(), CANVAS_HEIGHT);

        let leave = render(RenderOptions {
            kind: GreetingKind::Leave,
            user_name: "VeryLongUserNameThatShouldTruncateCleanly",
            group_name: "Test",
            member_count: 10,
            avatar: None,
            group_icon: None,
        })
        .unwrap();
        assert!(!leave.is_empty());
    }
}
