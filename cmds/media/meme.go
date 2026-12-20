package media

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"strings"
	"sync"

	hc "neo/context"
	"neo/core"

	"go.mau.fi/whatsmeow"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	_ "golang.org/x/image/webp"
)

func init() { core.Default.Register(Meme) }

// memeFont is parsed once: opentype.Parse on every render wastes work on a
// font that never changes.
var memeFont = sync.OnceValue(func() *opentype.Font {
	parsed, _ := opentype.Parse(gobold.TTF)
	return parsed
})

var Meme = &core.Command{
	Name:        "meme",
	Aliases:     []string{"mim", "smeme"},
	Category:    "media",
	Description: "Menambahkan teks atas/bawah ke foto menjadi meme",
	Usage:       "meme <teks atas>|<teks bawah> [-s]",
	Example:     "meme ketika bug|tapi lulus build",
	Guide: "Kirim foto dengan caption perintah ini, atau balas fotonya. " +
		"Pisahkan teks atas dan bawah dengan tanda `|`; salah satunya boleh kosong.\n" +
		"Tambahkan *-s* (atau pakai alias *smeme*) untuk mengirim hasilnya sebagai stiker.\n" +
		"Contoh: `meme atas|bawah` atau `meme cuma teks atas`.",
	Run: func(ctx *hc.Ctx) {
		args, asSticker := splitFlag(ctx.Arguments(), "-s")
		if ctx.Cmd() == "smeme" {
			asSticker = true
		}
		if len(args) == 0 {
			ctx.Usage("Teks meme belum dikirim.")
			return
		}

		msg := ctx.Message()
		quoted := hc.GetQuotedMessage(msg)

		var downloadable whatsmeow.DownloadableMessage
		switch {
		case msg.GetImageMessage() != nil:
			downloadable = msg.GetImageMessage()
		case quoted.GetImageMessage() != nil:
			downloadable = quoted.GetImageMessage()
		default:
			ctx.Usage("Kirim atau balas sebuah foto bersama perintah ini.")
			return
		}

		top, bottom := splitMemeText(strings.Join(args, " "))
		if top == "" && bottom == "" {
			ctx.Usage("Teks meme kosong.")
			return
		}

		data, err := ctx.DownloadMessage(downloadable)
		if err != nil {
			ctx.Reply("❌ Gagal mengunduh foto: " + err.Error())
			return
		}

		out, err := renderMeme(data, top, bottom)
		if err != nil {
			ctx.Reply("❌ Gagal membuat meme: " + err.Error())
			return
		}
		if asSticker {
			packName, publisher := stickerMeta(nil)
			sendImageSticker(ctx, out, packName, publisher)
			return
		}
		ctx.SendImage(out, "")
	},
}

// splitMemeText splits "atas|bawah" into its two lines. Without a pipe the
// whole text is the top line, matching the reference bot.
func splitMemeText(text string) (top, bottom string) {
	parts := strings.SplitN(text, "|", 2)
	top = strings.TrimSpace(parts[0])
	if len(parts) > 1 {
		bottom = strings.TrimSpace(parts[1])
	}
	return top, bottom
}

// renderMeme draws the classic top/bottom text over the photo and returns JPEG.
// The font is sized from the image height and wrapped to the image width, and
// text is white with a black outline so it stays readable on any background.
// Very large photos are scaled down first: the meme is a chat attachment, and
// rendering a full-resolution canvas costs far more than it is worth.
func renderMeme(imgData []byte, top, bottom string) ([]byte, error) {
	src, _, err := image.Decode(bytes.NewReader(imgData))
	if err != nil {
		return nil, fmt.Errorf("baca foto: %w", err)
	}

	b := src.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil, fmt.Errorf("foto tidak valid")
	}
	if maxDim := 2048; b.Dx() > maxDim || b.Dy() > maxDim {
		scale := float64(maxDim) / float64(max(b.Dx(), b.Dy()))
		w := max(1, int(float64(b.Dx())*scale))
		h := max(1, int(float64(b.Dy())*scale))
		scaled := image.NewRGBA(image.Rect(0, 0, w, h))
		xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), src, b, xdraw.Src, nil)
		src = scaled
		b = src.Bounds()
	}

	canvas := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(canvas, canvas.Bounds(), src, b.Min, draw.Src)

	fontSize := float64(b.Dy()) / 10
	if fontSize < 18 {
		fontSize = 18
	}
	parsed := memeFont()
	if parsed == nil {
		return nil, fmt.Errorf("siapkan font: font tidak valid")
	}
	face, err := opentype.NewFace(parsed, &opentype.FaceOptions{
		Size: fontSize, DPI: 72, Hinting: font.HintingFull,
	})
	if err != nil {
		return nil, fmt.Errorf("siapkan font: %w", err)
	}
	defer face.Close()

	lineHeight := int(fontSize) + 10
	maxWidth := b.Dx() - 10
	if maxWidth < 1 {
		maxWidth = 1
	}
	stroke := int(fontSize) / 12
	if stroke < 2 {
		stroke = 2
	}
	if stroke > 12 {
		stroke = 12
	}

	metrics := face.Metrics()
	ascent := metrics.Ascent.Round()
	descent := metrics.Descent.Round()

	drawLines(canvas, face, wrapMemeText(face, top, maxWidth), func(i int) int {
		return i*lineHeight + ascent
	}, stroke)
	lines := wrapMemeText(face, bottom, maxWidth)
	drawLines(canvas, face, lines, func(i int) int {
		return b.Dy() - descent - (len(lines)-1-i)*lineHeight
	}, stroke)

	var out bytes.Buffer
	if err := jpeg.Encode(&out, canvas, &jpeg.Options{Quality: 90}); err != nil {
		return nil, fmt.Errorf("encode meme: %w", err)
	}
	return out.Bytes(), nil
}

// drawLines paints every line centred horizontally. baseline gives the text
// baseline for line i; the outline is drawn first so the fill stays crisp.
func drawLines(dst *image.RGBA, face font.Face, lines []string, baseline func(int) int, stroke int) {
	black := image.NewUniform(color.Black)
	white := image.NewUniform(color.White)
	for i, line := range lines {
		width := font.MeasureString(face, line).Round()
		x := (dst.Bounds().Dx() - width) / 2
		y := baseline(i)
		for dy := -stroke; dy <= stroke; dy++ {
			for dx := -stroke; dx <= stroke; dx++ {
				if dx == 0 && dy == 0 {
					continue
				}
				d := &font.Drawer{Dst: dst, Src: black, Face: face, Dot: fixed.P(x+dx, y+dy)}
				d.DrawString(line)
			}
		}
		d := &font.Drawer{Dst: dst, Src: white, Face: face, Dot: fixed.P(x, y)}
		d.DrawString(line)
	}
}

// wrapMemeText breaks text into lines that fit maxWidth. Words longer than the
// line are split by rune so a single long token cannot overflow the image.
func wrapMemeText(face font.Face, text string, maxWidth int) []string {
	words := strings.Fields(text)
	if len(words) == 0 {
		return nil
	}

	var lines []string
	line := ""
	for _, word := range words {
		for font.MeasureString(face, word).Round() > maxWidth {
			cut := longestFittingPrefix(face, word, maxWidth)
			if cut == "" {
				break // a single glyph is already wider than the line
			}
			if line != "" {
				lines = append(lines, line)
				line = ""
			}
			lines = append(lines, cut)
			word = strings.TrimPrefix(word, cut)
		}
		if word == "" {
			continue
		}
		candidate := word
		if line != "" {
			candidate = line + " " + word
		}
		if line == "" || font.MeasureString(face, candidate).Round() <= maxWidth {
			line = candidate
			continue
		}
		lines = append(lines, line)
		line = word
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

// longestFittingPrefix returns the longest rune prefix of s that fits maxWidth.
func longestFittingPrefix(face font.Face, s string, maxWidth int) string {
	var out strings.Builder
	for _, r := range s {
		next := out.String() + string(r)
		if font.MeasureString(face, next).Round() > maxWidth {
			break
		}
		out.WriteRune(r)
	}
	return out.String()
}
