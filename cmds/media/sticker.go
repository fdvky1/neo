package media

import (
	"os"
	"path"
	"strings"

	hc "neo/context"
	"neo/core"
	"neo/helper"

	"go.mau.fi/whatsmeow"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
)

func init() {
	core.Default.Register(Sticker)
	core.Default.Use(audioStickerMiddleware)
}

var Sticker = &core.Command{
	Name:        "sticker",
	Aliases:     []string{"s", "stiker", "sa"},
	Category:    "media",
	Description: "Membuat stiker dari foto/video, atau menambah suara ke stiker yang dibalas",
	Usage:       "sticker [nama pack|penerbit] [-a]",
	Example:     "sticker My Pack|Nama Saya -a · lalu balas videonya",
	Guide: `*Cara pakai:*
• Kirim foto/video dengan caption perintah ini, atau balas fotonya.
• Video jadi stiker bergerak, maksimal 15 detik.
• Tambah *-a* untuk mengambil suara dari video yang dikirim/dibalas.
• Balas stiker lama dengan audio/voice note untuk menimpanya dengan suara baru.
• Alias *sa* otomatis memakai *-a*; tanpa video, ia membuat stiker kutipan.

*Nama pack:* tambahkan "nama pack|penerbit" setelah perintah. Urutan bebas.`,
	Run: func(ctx *hc.Ctx) {
		args, withAudio := splitFlag(ctx.Arguments(), "-a", "-audio")

		// The "sa" alias means "sticker with audio". A video (sent or quoted)
		// becomes a sound sticker; an image or sticker becomes a normal
		// sticker. With no media at all — plain text or a reply that is not
		// media — fall back to /quote, which turns text into a quoted sticker.
		if ctx.Cmd() == "sa" {
			switch saModeFor(ctx.Message(), hc.GetQuotedMessage(ctx.Message())) {
			case saAudio:
				withAudio = true
			case saSticker:
				withAudio = false
			case saQuote:
				Quote.Run(ctx)
				return
			}
		}

		packName, publisher := stickerMeta(args)

		msg := ctx.Message()
		quoted := hc.GetQuotedMessage(msg)

		var downloadable whatsmeow.DownloadableMessage
		var mediaType string
		switch {
		case msg.GetImageMessage() != nil:
			downloadable, mediaType = msg.GetImageMessage(), "image"
		case quoted.GetImageMessage() != nil:
			downloadable, mediaType = quoted.GetImageMessage(), "image"
		case msg.GetVideoMessage() != nil:
			downloadable, mediaType = msg.GetVideoMessage(), "video"
		case quoted.GetVideoMessage() != nil:
			downloadable, mediaType = quoted.GetVideoMessage(), "video"
		case quoted.GetStickerMessage() != nil:
			downloadable, mediaType = quoted.GetStickerMessage(), "sticker"
		case msg.GetStickerMessage() != nil:
			downloadable, mediaType = msg.GetStickerMessage(), "sticker"
		default:
			ctx.Usage("Tidak ada foto/video/stiker yang bisa dijadikan stiker. Balas fotonya, atau kirim foto dengan caption perintah.")
			return
		}

		if withAudio {
			if mediaType != "video" {
				ctx.Usage("Opsi -a (stiker bersuara) hanya untuk video yang punya suara.")
				return
			}
			data, err := ctx.DownloadMessage(downloadable)
			if err != nil {
				ctx.Reply("❌ Gagal mengunduh video: " + err.Error())
				return
			}
			sendAudioSticker(ctx, data, nil, packName, publisher)
			return
		}

		data, err := ctx.DownloadMessage(downloadable)
		if err != nil {
			ctx.Reply("❌ Gagal mengunduh media: " + err.Error())
			return
		}

		if mediaType == "image" {
			sendImageSticker(ctx, data, packName, publisher)
			return
		}

		webp := data
		if mediaType == "video" {
			webp, err = helper.ConvertVideoToWebp(data)
			if err != nil {
				ctx.Reply("❌ Gagal membuat stiker: " + err.Error())
				return
			}
		}
		sendSticker(ctx, webp, packName, publisher)
	},
}

// sendImageSticker turns an image into a webp sticker with metadata and sends it.
func sendImageSticker(ctx *hc.Ctx, img []byte, packName, publisher string) {
	webp, err := helper.ConvertImageToWebp(img)
	if err != nil {
		ctx.Reply("❌ Gagal membuat stiker: " + err.Error())
		return
	}
	sendSticker(ctx, webp, packName, publisher)
}

// sendSticker injects the sticker metadata into an already-webp image and sends it.
func sendSticker(ctx *hc.Ctx, webp []byte, packName, publisher string) {
	finalSticker, err := helper.InjectExif(webp, packName, publisher)
	if err != nil {
		ctx.Reply("❌ Gagal menambahkan metadata stiker: " + err.Error())
		return
	}
	ctx.SendSticker(finalSticker)
}

func stickerMeta(args []string) (packName, publisher string) {
	packName = os.Getenv("STICKER_NAME")
	if packName == "" {
		packName = "Bot"
	}
	publisher = os.Getenv("STICKER_PUBLISHER")
	if publisher == "" {
		publisher = "Bot"
	}
	if len(args) > 0 {
		parts := strings.Split(strings.Join(args, " "), "|")
		packName = strings.TrimSpace(parts[0])
		if len(parts) > 1 {
			publisher = strings.TrimSpace(parts[1])
		} else {
			publisher = ""
		}
	}
	return packName, publisher
}

// saMode is what the "sa" alias should produce for the current message.
type saMode int

const (
	saQuote   saMode = iota // no media: fall back to /quote
	saSticker               // still image/sticker: normal sticker
	saAudio                 // video: sound sticker
)

// saModeFor decides how the "sa" alias handles a message. Video wins over a
// still image when both are present, because only video carries audio.
func saModeFor(msg, quoted *waE2E.Message) saMode {
	if msg.GetVideoMessage() != nil || quoted.GetVideoMessage() != nil {
		return saAudio
	}
	if msg.GetImageMessage() != nil || quoted.GetImageMessage() != nil ||
		msg.GetStickerMessage() != nil || quoted.GetStickerMessage() != nil {
		return saSticker
	}
	return saQuote
}

// couldBeAudio filters out documents that ffmpeg cannot turn into audio before
// downloading them. The mimetype is sender-supplied, so it only rules files out,
// never in: a positive answer still goes through ffmpeg.
func couldBeAudio(mimetype, filename string) bool {
	ext := strings.ToLower(path.Ext(filename))
	switch ext {
	case ".mp3", ".m4a", ".aac", ".ogg", ".opus", ".oga", ".wav", ".flac",
		".amr", ".wma", ".aiff", ".aif", ".mp4", ".mkv", ".webm", ".mov", ".3gp", ".m4v":
		return true
	}
	// Covers audio/*, video/*, and application/ogg; anything else (pdf, zip, docx) is out.
	return strings.HasPrefix(mimetype, "audio/") || strings.HasPrefix(mimetype, "video/") ||
		mimetype == "application/ogg"
}

// splitFlag strips any of names (case-insensitive) from args, reporting whether
// one was present, so flags are not read as pack names or meme text.
func splitFlag(args []string, names ...string) (rest []string, found bool) {
	for _, a := range args {
		matched := false
		for _, n := range names {
			if strings.EqualFold(a, n) {
				matched = true
				break
			}
		}
		if matched {
			found = true
			continue
		}
		rest = append(rest, a)
	}
	return rest, found
}

// sendAudioSticker builds a sound sticker from video (or an existing webp plus
// video audio) and sends it.
func sendAudioSticker(ctx *hc.Ctx, videoData, webp []byte, packName, publisher string) {
	if webp == nil {
		var err error
		webp, err = helper.ConvertVideoToWebp(videoData)
		if err != nil {
			ctx.Reply("❌ Gagal membuat stiker: " + err.Error())
			return
		}
	}

	ogg, seconds, err := helper.ConvertAudioToOgg(videoData)
	if err != nil {
		ctx.Reply("❌ Gagal mengambil suara dari video (video tanpa audio?): " + err.Error())
		return
	}
	sendStickerWithAudio(ctx, webp, ogg, seconds, 512, 512, true, packName, publisher)
}

// sendStickerWithAudio injects the audio into the webp sticker and sends it.
func sendStickerWithAudio(ctx *hc.Ctx, webp, ogg []byte, seconds, width, height uint32, animated bool, packName, publisher string) {
	if len(ogg) > helper.MaxStickerSize {
		ctx.Reply("❌ Audio stiker harus di bawah 1 MB.")
		return
	}
	finalSticker, err := helper.InjectSoundExif(webp, packName, publisher, ogg)
	if err != nil {
		ctx.Reply("❌ Gagal menyiapkan stiker: " + err.Error())
		return
	}
	if err := ctx.SendAudioSticker(finalSticker, ogg, seconds, width, height, animated); err != nil {
		ctx.Reply("❌ Gagal mengirim stiker bersuara: " + err.Error())
	}
}

// audioStickerMiddleware adds audio from a replied audio/document to an
// existing sticker. Silent for non-audio documents; they fall through to /sticker.
func audioStickerMiddleware(ctx *hc.Ctx) bool {
	msg := ctx.Message()
	sticker := hc.GetQuotedMessage(msg).GetStickerMessage()
	if sticker == nil {
		return false
	}

	var source whatsmeow.DownloadableMessage
	silent := false
	switch {
	case msg.GetAudioMessage() != nil:
		source = msg.GetAudioMessage()
	case msg.GetDocumentMessage() != nil:
		doc := msg.GetDocumentMessage()
		if !couldBeAudio(doc.GetMimetype(), doc.GetFileName()) {
			return false
		}
		source, silent = doc, true
	default:
		return false
	}

	args, _ := splitFlag(ctx.Arguments(), "-a", "-audio")
	packName, publisher := stickerMeta(args)

	audioData, err := ctx.DownloadMessage(source)
	if err != nil {
		ctx.Reply("❌ Gagal mengunduh audio: " + err.Error())
		return true
	}
	ogg, seconds, err := helper.ConvertAudioToOgg(audioData)
	if err != nil {
		if silent {
			return false
		}
		ctx.Reply("❌ Gagal mengonversi audio: " + err.Error())
		return true
	}
	webpData, err := ctx.DownloadMessage(sticker)
	if err != nil {
		ctx.Reply("❌ Gagal mengunduh stiker: " + err.Error())
		return true
	}
	sendStickerWithAudio(ctx, webpData, ogg, seconds, sticker.GetWidth(), sticker.GetHeight(), sticker.GetIsAnimated(), packName, publisher)
	return true
}
