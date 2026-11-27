package media

import (
	"context"
	"fmt"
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
	core.Default.Use(func(ctx *hc.Ctx) bool {
		msg := ctx.Message()
		sticker := hc.GetQuotedMessage(msg).GetStickerMessage()
		if sticker == nil {
			return false
		}
		// The document mimetype only filters obvious non-audio before downloading;
		// ffmpeg still decides, and no audio stream falls through to the sticker command.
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
		args, _ := splitAudioFlag(ctx.Arguments())
		return createAudioSticker(ctx, sticker, source, args, silent)
	})
}

var Sticker = &core.Command{
	Name:        "sticker",
	Aliases:     []string{"s", "stiker"},
	Category:    "media",
	Description: "Create sticker from image/video or add audio to a replied sticker",
	Run: func(ctx *hc.Ctx) {
		// go ctx.React("👌")

		args, withAudio := splitAudioFlag(ctx.Arguments())
		packName, publisher := stickerMeta(args)

		msg := ctx.Message()
		quoted := hc.GetQuotedMessage(msg)

		var err error
		var rawWebp []byte
		var mediaData []byte
		var downloadable whatsmeow.DownloadableMessage
		var mediaType string

		switch {
		case msg.GetImageMessage() != nil:
			downloadable, mediaType = msg.GetImageMessage(), "image"
		case quoted != nil && quoted.GetImageMessage() != nil:
			downloadable, mediaType = quoted.GetImageMessage(), "image"
		case msg.GetVideoMessage() != nil:
			downloadable, mediaType = msg.GetVideoMessage(), "video"
		case quoted != nil && quoted.GetVideoMessage() != nil:
			downloadable, mediaType = quoted.GetVideoMessage(), "video"
		case quoted != nil && quoted.GetStickerMessage() != nil:
			downloadable, mediaType = quoted.GetStickerMessage(), "sticker"
		}

		if downloadable != nil {
			mediaData, err = ctx.Client().Download(context.Background(), downloadable)
			if err == nil {
				switch mediaType {
				case "image":
					rawWebp, err = helper.ConvertImageToWebp(mediaData)
				case "video":
					rawWebp, err = helper.ConvertVideoToWebp(mediaData)
				case "sticker":
					rawWebp = mediaData
				}
			}
		} else {
			ctx.Reply("error: reply to image/video/sticker or send with caption")
			return
		}

		if err != nil {
			ctx.Reply(fmt.Sprintf("error processing media: %v", err))
			return
		}

		if withAudio {
			if mediaType != "video" {
				ctx.Reply("error: -a only works with a video that has an audio track")
				return
			}
			ogg, seconds, err := helper.ConvertAudioToOgg(mediaData)
			if err != nil {
				ctx.Reply(fmt.Sprintf("error extracting audio: %v", err))
				return
			}
			if len(ogg) > helper.MaxStickerSize {
				ctx.Reply("error: audio sticker audio must be under 1 MB")
				return
			}
			finalSticker, err := helper.InjectSoundExif(rawWebp, packName, publisher, ogg)
			if err != nil {
				ctx.Reply(fmt.Sprintf("error injecting EXIF: %v", err))
				return
			}
			if err := ctx.SendAudioSticker(finalSticker, ogg, seconds, 512, 512, true); err != nil {
				ctx.Reply(fmt.Sprintf("error sending audio sticker: %v", err))
			}
			return
		}

		finalSticker, err := helper.InjectExif(rawWebp, packName, publisher)
		if err != nil {
			ctx.Reply(fmt.Sprintf("error injecting EXIF: %v", err))
			return
		}

		ctx.SendSticker(finalSticker)
	},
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

// splitAudioFlag strips the -a/-audio flag so it is not read as a pack name.
func splitAudioFlag(args []string) (rest []string, withAudio bool) {
	for _, a := range args {
		if strings.EqualFold(a, "-a") || strings.EqualFold(a, "-audio") {
			withAudio = true
			continue
		}
		rest = append(rest, a)
	}
	return rest, withAudio
}

func createAudioSticker(ctx *hc.Ctx, sticker *waE2E.StickerMessage, source whatsmeow.DownloadableMessage, args []string, silent bool) bool {
	packName, publisher := stickerMeta(args)
	audioData, err := ctx.Client().Download(context.Background(), source)
	if err != nil {
		ctx.Reply(fmt.Sprintf("error downloading audio: %v", err))
		return true
	}
	ogg, seconds, err := helper.ConvertAudioToOgg(audioData)
	if err != nil {
		if silent {
			// Not audio after all: let the sticker command handle the reply.
			return false
		}
		ctx.Reply(fmt.Sprintf("error converting audio: %v", err))
		return true
	}
	if len(ogg) > helper.MaxStickerSize {
		ctx.Reply("error: audio sticker audio must be under 1 MB")
		return true
	}

	webpData, err := ctx.Client().Download(context.Background(), sticker)
	if err != nil {
		ctx.Reply(fmt.Sprintf("error downloading sticker: %v", err))
		return true
	}
	finalSticker, err := helper.InjectSoundExif(webpData, packName, publisher, ogg)
	if err != nil {
		ctx.Reply(fmt.Sprintf("error preparing sticker: %v", err))
		return true
	}
	w, h := sticker.GetWidth(), sticker.GetHeight()
	if err := ctx.SendAudioSticker(finalSticker, ogg, seconds, w, h, sticker.GetIsAnimated()); err != nil {
		ctx.Reply(fmt.Sprintf("error sending audio sticker: %v", err))
	}
	return true
}
