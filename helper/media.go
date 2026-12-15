package helper

import (
	"fmt"
	"strings"

	"neo/api"
	hc "neo/context"

	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
)

// ConvertToMP3 converts audio to mp3. Audio downloads no longer convert
// (m4a plays on WhatsApp as-is), so this is kept for callers that need an
// explicit mp3 file.
func ConvertToMP3(data []byte) ([]byte, error) {
	out, err := runFFmpeg(data, "-f", "mp3", "-ab", "128k", "pipe:1")
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SendMedia uploads data as the WhatsApp media type matching its MIME type.
// WhatsApp only plays mp4/3gp video and mp4/ogg/mp3 audio; other containers are
// sent as a document instead of failing to render.
func SendMedia(ctx *hc.Ctx, data []byte, mime, caption string) {
	switch {
	case strings.HasPrefix(mime, "video/mp4"), strings.HasPrefix(mime, "video/3gpp"):
		ctx.SendVideo(data, caption)
	case strings.HasPrefix(mime, "image/"):
		ctx.SendImage(data, caption)
	case strings.HasPrefix(mime, "audio/"):
		ctx.SendAudio(data)
	default:
		ctx.SendDocument(data, "media", "media"+ExtByMIME(mime))
	}
}

// ExtByMIME returns the file extension (with dot) for a MIME type.
func ExtByMIME(mime string) string {
	switch {
	case strings.HasPrefix(mime, "video/mp4"):
		return ".mp4"
	case strings.HasPrefix(mime, "video/webm"):
		return ".webm"
	case strings.HasPrefix(mime, "video/quicktime"):
		return ".mov"
	case strings.HasPrefix(mime, "video/x-matroska"):
		return ".mkv"
	case strings.HasPrefix(mime, "video/"):
		return ".video"
	case strings.HasPrefix(mime, "image/jpeg"):
		return ".jpg"
	case strings.HasPrefix(mime, "image/png"):
		return ".png"
	case strings.HasPrefix(mime, "image/gif"):
		return ".gif"
	case strings.HasPrefix(mime, "image/webp"):
		return ".webp"
	case strings.HasPrefix(mime, "audio/mpeg"), strings.HasPrefix(mime, "audio/mp3"):
		return ".mp3"
	case strings.HasPrefix(mime, "audio/"):
		return ".m4a"
	default:
		return ".bin"
	}
}

// SanitizeFilename strips characters that are unsafe in a WhatsApp document
// filename and caps the length.
func SanitizeFilename(name string) string {
	replacer := strings.NewReplacer(
		"/", "_", "\\", "_", ":", "_", "*", "_", "?", "_",
		"\"", "_", "<", "_", ">", "_", "|", "_", "\n", " ", "\r", " ", "\t", " ",
	)
	name = strings.TrimSpace(replacer.Replace(name))
	if len(name) > 100 {
		name = name[:100]
	}
	return name
}

// FormatList renders the format picker text shared by YouTube and Facebook.
func FormatList(res *api.YtDownloadResult) string {
	var b strings.Builder
	b.WriteString("🎬 *" + res.Title + "*\n")
	b.WriteString("\n*Video*\n")
	for _, f := range res.VideoFormats {
		if f.URL != "" {
			fmt.Fprintf(&b, "• %s — %s %s (%s)\n", f.FormatID, f.Resolution, f.Ext, FormatSize(f.Filesize))
		}
	}
	b.WriteString("\n*Audio*\n")
	for _, f := range res.AudioFormats {
		if f.URL != "" {
			fmt.Fprintf(&b, "• %s — %s (%s)\n", f.FormatID, f.Ext, FormatSize(f.Filesize))
		}
	}
	b.WriteString("\nBalas pesan ini dengan kode format, contoh: *18*")
	return b.String()
}

func FormatSize(bytes int64) string {
	if bytes <= 0 {
		return "? MB"
	}
	if bytes < 1024*1024 {
		return fmt.Sprintf("%d KB", bytes/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(bytes)/(1024*1024))
}

// SendFormatPicker sends the video thumbnail plus the format list and remembers
// the result for this sender. Falls back to a text list if the image cannot be
// downloaded or uploaded — without the list the format codes are unknowable.
func SendFormatPicker(ctx *hc.Ctx, res *api.YtDownloadResult) {
	api.SetFormats(ctx.ChatJID().String(), ctx.SenderJID().String(), res)

	caption := FormatList(res)
	// The API thumbnail is WebP (invisible in the mobile app); the same video
	// as JPEG is at i.ytimg.com/vi/<id>/hqdefault.jpg.
	if res.VideoID != "" {
		if thumb, _, err := api.Download("https://i.ytimg.com/vi/" + res.VideoID + "/hqdefault.jpg"); err == nil {
			if img, err := ctx.UploadImage(thumb, caption); err == nil {
				ctx.SendMessage(&waE2E.Message{ImageMessage: img})
				return
			}
		}
	}
	ctx.Send(caption)
}

// SendSelectedFormat downloads and sends the format the user picked.
func SendSelectedFormat(ctx *hc.Ctx, res *api.YtDownloadResult, formatID, caption string) {
	f, _, ok := res.Find(formatID)
	if !ok {
		ctx.Reply("❌ Format *" + formatID + "* tidak tersedia. Balas daftar format dengan kode yang ada.")
		return
	}

	ctx.Send("📥 Mengunduh format " + formatID + "...")
	data, mime, err := api.Download(f.URL)
	if err != nil {
		ctx.Reply("❌ Gagal mengunduh: " + err.Error())
		return
	}

	// Audio (m4a included) is playable on WhatsApp as-is, so no conversion.
	SendMedia(ctx, data, mime, caption)
}
