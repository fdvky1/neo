// Package greeting renders and sends group welcome/leave cards.
//
// The card is drawn in pure Go: the background is decoded once and copied per
// event, avatars are scaled and masked with x/image/draw, and text uses an
// embedded bold font. No canvas, cairo or libvips is involved, so rendering
// stays cheap and works on any platform the bot already builds for.
package greeting

import (
	"bytes"
	"embed"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"math"
	"strings"
	"sync"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	_ "golang.org/x/image/webp"
)

// Card size. WhatsApp shows a landscape preview; 1024x450 keeps the text
// readable without producing a large upload.
const (
	CanvasWidth  = 1024
	CanvasHeight = 450
)

// Greeting kinds.
const (
	KindWelcome = "welcome"
	KindLeave   = "leave"
)

var (
	//go:embed assets/welcome.jpg assets/leave.jpg assets/avatar.png
	assets embed.FS

	assetsOnce sync.Once
	assetsErr  error

	// renderMu serializes drawing because font.Face is not safe for concurrent
	// use. It only covers the CPU work, so uploads still overlap.
	renderMu sync.Mutex

	welcomeBg      *image.RGBA
	leaveBg        *image.RGBA
	fallbackAvatar image.Image
	faces          map[int]font.Face
)

// RenderOptions is everything a card needs. Missing avatar bytes fall back to
// the embedded placeholder, so a card is always produced.
type RenderOptions struct {
	Kind        string // KindWelcome or KindLeave
	UserName    string // shown under the avatar: push name, else phone number
	GroupName   string
	MemberCount int
	Avatar      []byte // the joining/leaving member's profile picture
	GroupIcon   []byte // the group's profile picture
}

// Render draws the card and returns JPEG bytes.
func Render(opts RenderOptions) ([]byte, error) {
	if err := loadAssets(); err != nil {
		return nil, err
	}

	renderMu.Lock()
	defer renderMu.Unlock()

	canvas := image.NewRGBA(image.Rect(0, 0, CanvasWidth, CanvasHeight))
	bg := welcomeBg
	if opts.Kind == KindLeave {
		bg = leaveBg
	}
	draw.Draw(canvas, canvas.Bounds(), bg, image.Point{}, draw.Src)

	avatar := decodeOr(opts.Avatar, fallbackAvatar)
	icon := decodeOr(opts.GroupIcon, fallbackAvatar)

	// Member avatar: orange ring, left side.
	drawAvatar(canvas, avatar, image.Pt(180, 160), 106, 10, color.RGBA{R: 0xff, G: 0xa2, B: 0x00, A: 0xff})
	// Group icon: dark ring, right side.
	drawAvatar(canvas, icon, image.Pt(874, 250), 80, 8, color.RGBA{R: 0x23, G: 0x27, B: 0x2a, A: 0xff})

	white := image.NewUniform(color.White)
	drawCentered(canvas, faces[36], white, opts.UserName, 180, 398, 330)
	drawCentered(canvas, faces[36], white, opts.GroupName, 799, 406, 330)
	drawLeft(canvas, faces[22], white, fmt.Sprintf("-%d anggota", opts.MemberCount), 90, 435)

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, canvas, &jpeg.Options{Quality: 88}); err != nil {
		return nil, fmt.Errorf("encode greeting card: %w", err)
	}
	return buf.Bytes(), nil
}

func loadAssets() error {
	assetsOnce.Do(func() {
		if welcomeBg, assetsErr = decodeRGBA("assets/welcome.jpg"); assetsErr != nil {
			return
		}
		if leaveBg, assetsErr = decodeRGBA("assets/leave.jpg"); assetsErr != nil {
			return
		}
		if fallbackAvatar, assetsErr = decodeImage("assets/avatar.png"); assetsErr != nil {
			return
		}

		parsed, err := opentype.Parse(gobold.TTF)
		if err != nil {
			assetsErr = fmt.Errorf("parse embedded font: %w", err)
			return
		}
		faces = make(map[int]font.Face, 2)
		for _, size := range []float64{36, 22} {
			face, err := opentype.NewFace(parsed, &opentype.FaceOptions{
				Size: size, DPI: 72, Hinting: font.HintingFull,
			})
			if err != nil {
				assetsErr = fmt.Errorf("create font face: %w", err)
				return
			}
			faces[int(size)] = face
		}
	})
	return assetsErr
}

func decodeImage(name string) (image.Image, error) {
	data, err := assets.ReadFile(name)
	if err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", name, err)
	}
	return img, nil
}

func decodeRGBA(name string) (*image.RGBA, error) {
	img, err := decodeImage(name)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	return rgba, nil
}

// decodeOr decodes optional avatar bytes, falling back when they are missing or
// not a supported image. A broken profile picture must not break the greeting.
func decodeOr(data []byte, fallback image.Image) image.Image {
	if len(data) > 0 {
		if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
			return img
		}
	}
	return fallback
}

// drawAvatar paints a ring and a center-cropped circular picture inside it.
func drawAvatar(dst *image.RGBA, src image.Image, center image.Point, radius, ring int, ringColor color.RGBA) {
	fillCircle(dst, center.X, center.Y, radius+ring, ringColor)

	diameter := radius * 2
	scaled := image.NewRGBA(image.Rect(0, 0, diameter, diameter))
	scaleCover(scaled, src)

	mask := circleMask(diameter, radius)
	rect := image.Rect(center.X-radius, center.Y-radius, center.X+radius, center.Y+radius)
	draw.DrawMask(dst, rect, scaled, image.Point{}, mask, image.Point{}, draw.Over)
}

// scaleCover center-crops src to a square and scales it to fill dst.
func scaleCover(dst *image.RGBA, src image.Image) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return
	}
	side := w
	if h < side {
		side = h
	}
	crop := image.Rect(
		b.Min.X+(w-side)/2, b.Min.Y+(h-side)/2,
		b.Min.X+(w-side)/2+side, b.Min.Y+(h-side)/2+side,
	)
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, crop, xdraw.Src, nil)
}

// circleMask returns an antialiased alpha mask for a circle of the given radius.
func circleMask(diameter, radius int) *image.Alpha {
	mask := image.NewAlpha(image.Rect(0, 0, diameter, diameter))
	center := float64(diameter) / 2
	r := float64(radius)
	r2 := r * r
	for y := 0; y < diameter; y++ {
		dy := float64(y) + 0.5 - center
		for x := 0; x < diameter; x++ {
			dx := float64(x) + 0.5 - center
			d2 := dx*dx + dy*dy
			if d2 >= r2+2*r {
				continue
			}
			coverage := 1.0
			if d2 > r2-2*r {
				coverage = r - math.Sqrt(d2) + 0.5
				if coverage <= 0 {
					continue
				}
				if coverage > 1 {
					coverage = 1
				}
			}
			mask.SetAlpha(x, y, color.Alpha{A: uint8(coverage * 255)})
		}
	}
	return mask
}

// fillCircle paints an antialiased filled circle.
func fillCircle(dst *image.RGBA, cx, cy, radius int, c color.RGBA) {
	centerX, centerY := float64(cx), float64(cy)
	r := float64(radius)
	r2 := r * r
	bounds := dst.Bounds()
	for y := cy - radius - 1; y <= cy+radius+1; y++ {
		dy := float64(y) + 0.5 - centerY
		for x := cx - radius - 1; x <= cx+radius+1; x++ {
			if x < bounds.Min.X || x >= bounds.Max.X || y < bounds.Min.Y || y >= bounds.Max.Y {
				continue
			}
			dx := float64(x) + 0.5 - centerX
			d2 := dx*dx + dy*dy
			if d2 >= r2+2*r {
				continue
			}
			coverage := 1.0
			if d2 > r2-2*r {
				coverage = r - math.Sqrt(d2) + 0.5
				if coverage <= 0 {
					continue
				}
				if coverage > 1 {
					coverage = 1
				}
			}
			blendPixel(dst, x, y, c, coverage)
		}
	}
}

func blendPixel(dst *image.RGBA, x, y int, c color.RGBA, coverage float64) {
	i := dst.PixOffset(x, y)
	a := coverage * float64(c.A) / 255
	inv := 1 - a
	dst.Pix[i+0] = uint8(float64(dst.Pix[i+0])*inv + float64(c.R)*a)
	dst.Pix[i+1] = uint8(float64(dst.Pix[i+1])*inv + float64(c.G)*a)
	dst.Pix[i+2] = uint8(float64(dst.Pix[i+2])*inv + float64(c.B)*a)
	dst.Pix[i+3] = uint8(float64(dst.Pix[i+3])*inv + float64(c.A)*a)
}

func drawCentered(dst *image.RGBA, face font.Face, src image.Image, text string, centerX, baseline, maxWidth int) {
	text = oneLine(text)
	if text == "" {
		return
	}
	text = truncateToWidth(face, text, maxWidth)
	width := font.MeasureString(face, text).Round()
	d := &font.Drawer{
		Dst:  dst,
		Src:  src,
		Face: face,
		Dot:  fixed.P(centerX-width/2, baseline),
	}
	d.DrawString(text)
}

func drawLeft(dst *image.RGBA, face font.Face, src image.Image, text string, x, baseline int) {
	text = oneLine(text)
	if text == "" {
		return
	}
	d := &font.Drawer{Dst: dst, Src: src, Face: face, Dot: fixed.P(x, baseline)}
	d.DrawString(text)
}

// oneLine flattens newlines so multi-line group names cannot overflow the card.
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\n", " ")), " ")
}

// truncateToWidth shortens text with an ellipsis until it fits maxWidth pixels.
func truncateToWidth(face font.Face, text string, maxWidth int) string {
	if font.MeasureString(face, text).Round() <= maxWidth {
		return text
	}
	const ellipsis = "…"
	remaining := maxWidth - font.MeasureString(face, ellipsis).Round()
	var b strings.Builder
	width := 0
	for _, r := range text {
		rw := font.MeasureString(face, string(r)).Round()
		if width+rw > remaining {
			break
		}
		b.WriteRune(r)
		width += rw
	}
	return b.String() + ellipsis
}
