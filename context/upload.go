package context

import (
	stdctx "context"
	"strings"
	"time"

	"github.com/gabriel-vasile/mimetype"
	"go.mau.fi/whatsmeow"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func (c *Ctx) UploadImage(bytes []byte, caption string) (*waE2E.ImageMessage, error) {
	mime := mimetype.Detect(bytes)
	resp, err := c.client.Upload(stdctx.Background(), bytes, whatsmeow.MediaImage)
	if err != nil {
		return nil, err
	}
	return &waE2E.ImageMessage{
		Caption:       proto.String(caption),
		Mimetype:      proto.String(mime.String()),
		URL:           &resp.URL,
		DirectPath:    &resp.DirectPath,
		MediaKey:      resp.MediaKey,
		FileEncSHA256: resp.FileEncSHA256,
		FileSHA256:    resp.FileSHA256,
		FileLength:    &resp.FileLength,
	}, nil
}

func (c *Ctx) UploadVideo(bytes []byte, caption string) (*waE2E.VideoMessage, error) {
	mime := mimetype.Detect(bytes)
	resp, err := c.client.Upload(stdctx.Background(), bytes, whatsmeow.MediaVideo)
	if err != nil {
		return nil, err
	}
	return &waE2E.VideoMessage{
		Caption:       proto.String(caption),
		Mimetype:      proto.String(mime.String()),
		URL:           &resp.URL,
		DirectPath:    &resp.DirectPath,
		MediaKey:      resp.MediaKey,
		FileEncSHA256: resp.FileEncSHA256,
		FileSHA256:    resp.FileSHA256,
		FileLength:    &resp.FileLength,
	}, nil
}

func (c *Ctx) UploadAudio(bytes []byte) (*waE2E.AudioMessage, error) {
	mime := mimetype.Detect(bytes).String()
	if mime == "video/mp4" {
		mime = "audio/mp4"
	}

	resp, err := c.client.Upload(stdctx.Background(), bytes, whatsmeow.MediaAudio)
	if err != nil {
		return nil, err
	}
	return &waE2E.AudioMessage{
		Mimetype:      proto.String(mime),
		URL:           &resp.URL,
		DirectPath:    &resp.DirectPath,
		MediaKey:      resp.MediaKey,
		FileEncSHA256: resp.FileEncSHA256,
		FileSHA256:    resp.FileSHA256,
		FileLength:    &resp.FileLength,
	}, nil
}

func (c *Ctx) UploadDocument(bytes []byte, title, filename string) (*waE2E.DocumentMessage, error) {
	mime := mimetype.Detect(bytes)
	resp, err := c.client.Upload(stdctx.Background(), bytes, whatsmeow.MediaDocument)
	if err != nil {
		return nil, err
	}
	return &waE2E.DocumentMessage{
		Title:         proto.String(title),
		FileName:      proto.String(filename),
		Mimetype:      proto.String(mime.String()),
		URL:           &resp.URL,
		DirectPath:    &resp.DirectPath,
		MediaKey:      resp.MediaKey,
		FileEncSHA256: resp.FileEncSHA256,
		FileSHA256:    resp.FileSHA256,
		FileLength:    &resp.FileLength,
	}, nil
}

func (c *Ctx) UploadSticker(bytes []byte) (*waE2E.StickerMessage, error) {
	resp, err := c.client.Upload(stdctx.Background(), bytes, whatsmeow.MediaImage)
	if err != nil {
		return nil, err
	}
	return &waE2E.StickerMessage{
		Mimetype:      proto.String("image/webp"),
		URL:           &resp.URL,
		DirectPath:    &resp.DirectPath,
		MediaKey:      resp.MediaKey,
		FileEncSHA256: resp.FileEncSHA256,
		FileSHA256:    resp.FileSHA256,
		FileLength:    &resp.FileLength,
	}, nil
}

func (c *Ctx) SendImage(bytes []byte, caption string) {
	img, err := c.UploadImage(bytes, caption)
	if err != nil {
		c.Reply("Failed to upload image: " + err.Error())
		return
	}
	c.SendMessage(&waE2E.Message{ImageMessage: img})
}

func (c *Ctx) SendVideo(bytes []byte, caption string) {
	vid, err := c.UploadVideo(bytes, caption)
	if err != nil {
		c.Reply("Failed to upload video: " + err.Error())
		return
	}
	c.SendMessage(&waE2E.Message{VideoMessage: vid})
}

func (c *Ctx) SendAudio(bytes []byte) {
	aud, err := c.UploadAudio(bytes)
	if err != nil {
		c.Reply("Failed to upload audio: " + err.Error())
		return
	}
	c.SendMessage(&waE2E.Message{AudioMessage: aud})
}

func (c *Ctx) SendDocument(bytes []byte, title, filename string) {
	doc, err := c.UploadDocument(bytes, title, filename)
	if err != nil {
		c.Reply("Failed to upload document: " + err.Error())
		return
	}
	c.SendMessage(&waE2E.Message{DocumentMessage: doc})
}

func (c *Ctx) SendAudioSticker(webp, audio []byte, seconds uint32, width, height uint32, animated bool) error {
	stickerResp, err := c.client.Upload(stdctx.Background(), webp, whatsmeow.MediaImage)
	if err != nil {
		return err
	}
	audioResp, err := c.client.Upload(stdctx.Background(), audio, whatsmeow.MediaAudio)
	if err != nil {
		return err
	}

	if width == 0 || height == 0 {
		width, height = 512, 512
	}
	now := time.Now().Unix()
	sticker := &waE2E.StickerMessage{
		URL: &stickerResp.URL, DirectPath: &stickerResp.DirectPath,
		MediaKey: stickerResp.MediaKey, FileEncSHA256: stickerResp.FileEncSHA256,
		FileSHA256: stickerResp.FileSHA256, FileLength: &stickerResp.FileLength,
		Mimetype: proto.String("image/webp"), Height: proto.Uint32(height), Width: proto.Uint32(width),
		MediaKeyTimestamp: proto.Int64(now),
		IsAnimated:        proto.Bool(animated), Emojis: proto.String("🔊"),
		Audio: &waE2E.StickerMessage_AudioMessage{AudioMessage: &waE2E.AudioMessage{
			URL: &audioResp.URL, DirectPath: &audioResp.DirectPath,
			MediaKey: audioResp.MediaKey, FileEncSHA256: audioResp.FileEncSHA256,
			FileSHA256: audioResp.FileSHA256, FileLength: &audioResp.FileLength,
			MediaKeyTimestamp: proto.Int64(now),
			Mimetype:          proto.String("audio/ogg; codecs=opus"), Seconds: proto.Uint32(seconds),
		}},
	}
	_, err = c.client.SendMessage(stdctx.Background(), c.event.Info.Chat, &waE2E.Message{StickerMessage: sticker})
	return err
}

func (c *Ctx) SendSticker(bytes []byte) {
	sticker, err := c.UploadSticker(bytes)
	if err != nil {
		c.Reply("Failed to upload sticker: " + err.Error())
		return
	}
	c.SendMessage(&waE2E.Message{StickerMessage: sticker})
}

func matchExtension(ext string, list []string) bool {
	for _, e := range list {
		if strings.EqualFold(ext, e) {
			return true
		}
	}
	return false
}
