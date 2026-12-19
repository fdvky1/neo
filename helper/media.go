package helper

import (
	"fmt"
	"strings"
	"time"

	"neo/api"
	hc "neo/context"

	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// SendMedia uploads data as the WhatsApp media type matching its MIME type.
// WhatsApp only plays mp4/3gp video and mp4/ogg/mp3 audio; other containers are
// sent as a document instead of failing to render.
func SendMedia(ctx *hc.Ctx, data []byte, mime, caption string) {
	if ctx.AudioOnly() {
		mp3, err := ConvertToMP3(data)
		switch {
		case err == nil:
			data, mime = mp3, "audio/mpeg"
		case !strings.HasPrefix(mime, "image/"):
			ctx.Send("⚠️ Media tidak bisa dikonversi ke mp3 (" + err.Error() + "), dikirim sebagai dokumen.")
			sendAsDocument(ctx, data, mime, caption)
			return
		default:
			ctx.Send("⚠️ Media tidak bisa dikonversi ke mp3, dikirim dalam bentuk aslinya.")
		}
	}
	if ctx.DocumentOnly() || !isPlayable(mime) {
		sendAsDocument(ctx, data, mime, caption)
		return
	}
	switch {
	case strings.HasPrefix(mime, "video/mp4"), strings.HasPrefix(mime, "video/3gpp"):
		ctx.SendVideo(data, caption)
	case strings.HasPrefix(mime, "image/"):
		ctx.SendImage(data, caption)
	default:
		ctx.SendAudio(data)
	}
}

// isPlayable reports whether WhatsApp renders the MIME type inline; anything
// else has to go as a document.
func isPlayable(mime string) bool {
	return strings.HasPrefix(mime, "video/mp4") ||
		strings.HasPrefix(mime, "video/3gpp") ||
		strings.HasPrefix(mime, "image/") ||
		strings.HasPrefix(mime, "audio/")
}

func sendAsDocument(ctx *hc.Ctx, data []byte, mime, caption string) {
	name := SanitizeFilename(caption)
	if name == "" {
		name = "media"
	}
	ctx.SendDocument(data, caption, name+ExtByMIME(mime))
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

// FormatList renders the YouTube format picker text. Audio has no format
// codes: replying "audio"/"mp3" picks the best playable stream.
func FormatList(res *api.YtDownloadResult) string {
	var b strings.Builder
	b.WriteString("🎬 *" + res.Title + "*\n")
	b.WriteString("\n*Video*\n")
	for _, f := range res.VideoFormats {
		if f.URL != "" {
			fmt.Fprintf(&b, "• %s — %s %s (%s)\n", f.FormatID, f.Resolution, f.Ext, FormatSize(f.Filesize))
		}
	}
	b.WriteString("\nBalas *audio* atau *mp3* untuk audio terbaik, " +
		"atau balas kode format video di atas, contoh: *18*")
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
// the result for this sender. The list is edited when a format is picked and
// deleted when the picker times out unanswered.
func SendFormatPicker(ctx *hc.Ctx, res *api.YtDownloadResult) {
	chat, sender := ctx.ChatJID().String(), ctx.SenderJID().String()
	caption := FormatList(res)

	var sent *waE2E.Message
	// The API thumbnail is WebP (invisible in the mobile app); the same video
	// as JPEG is at i.ytimg.com/vi/<id>/hqdefault.jpg.
	if res.VideoID != "" {
		if thumb, _, err := api.Download("https://i.ytimg.com/vi/" + res.VideoID + "/hqdefault.jpg"); err == nil {
			if img, err := ctx.UploadImage(thumb, caption); err == nil {
				sent = &waE2E.Message{ImageMessage: img}
			}
		}
	}
	if sent == nil {
		sent = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text: proto.String(caption),
		}}
	}

	// A new picker replaces any previous one in place instead of stacking.
	var oldID string
	if old, ok := api.GetFormats(chat, sender); ok {
		oldID = old.MessageID
	}
	id, _ := ctx.EditOrResend(oldID, sent)
	session := &api.FormatSession{Result: res, MessageID: id, Message: sent, DocumentOnly: ctx.DocumentOnly()}
	api.SetFormats(chat, sender, session)

	time.AfterFunc(api.SessionTTL, func() {
		if api.ClearFormats(chat, sender, session) {
			ctx.RevokeMessage(id)
		}
	})
}

// SendSelectedFormat downloads and sends the format the user picked, editing
// the picker message to show progress instead of sending a new reply.
func SendSelectedFormat(ctx *hc.Ctx, session *api.FormatSession, formatID string) {
	f, ok := session.Result.Find(formatID)
	if !ok {
		ctx.Reply("❌ Format *" + formatID + "* tidak tersedia. Balas daftar format dengan kode yang ada.")
		return
	}
	sendSessionFormat(ctx, session, f, "📥 Mengunduh format "+formatID+"...")
}

// SendBestAudio downloads and sends the best playable audio from the picker,
// which is what replying "audio"/"mp3" does instead of naming a format code.
func SendBestAudio(ctx *hc.Ctx, session *api.FormatSession) {
	f, ok := session.Result.BestPlayableAudio()
	if !ok {
		ctx.Reply("❌ Tidak ada format audio yang bisa diputar. Balas kode format audio dari daftar.")
		return
	}
	sendSessionFormat(ctx, session, f, "📥 Mengunduh audio...")
}

func sendSessionFormat(ctx *hc.Ctx, session *api.FormatSession, f api.YtFormat, progress string) {
	if session.DocumentOnly {
		ctx.SetDocumentOnly(true)
	}
	// Edit the picker in place, falling back to a fresh message when WhatsApp
	// no longer allows the edit. Start the download after the edit so progress
	// is visible while the media is fetched.
	ctx.EditOrResend(session.MessageID, replacePickerText(session.Message, progress))

	data, mime, err := api.Download(f.URL)
	if err != nil {
		ctx.Reply("❌ Gagal mengunduh: " + err.Error())
		return
	}
	SendMedia(ctx, data, mime, session.Result.Title)
}

// replacePickerText returns a copy of a picker message with its text/caption
// replaced, keeping the media fields needed for WhatsApp to accept the edit.
func replacePickerText(msg *waE2E.Message, text string) *waE2E.Message {
	clone := proto.Clone(msg).(*waE2E.Message)
	switch {
	case clone.GetImageMessage() != nil:
		clone.ImageMessage.Caption = proto.String(text)
	case clone.GetExtendedTextMessage() != nil:
		clone.ExtendedTextMessage.Text = proto.String(text)
	default:
		return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text: proto.String(text),
		}}
	}
	return clone
}
