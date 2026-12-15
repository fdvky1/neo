package context

import (
	stdctx "context"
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

// sendUpload runs build and sends its message, replying with the error when
// the upload fails.
func (c *Ctx) sendUpload(kind string, build func() (*waE2E.Message, error)) {
	msg, err := build()
	if err != nil {
		c.Reply("Failed to upload " + kind + ": " + err.Error())
		return
	}
	c.SendMessage(msg)
}

func (c *Ctx) SendImage(bytes []byte, caption string) {
	c.sendUpload("image", func() (*waE2E.Message, error) {
		img, err := c.UploadImage(bytes, caption)
		return &waE2E.Message{ImageMessage: img}, err
	})
}

func (c *Ctx) SendVideo(bytes []byte, caption string) {
	c.sendUpload("video", func() (*waE2E.Message, error) {
		vid, err := c.UploadVideo(bytes, caption)
		return &waE2E.Message{VideoMessage: vid}, err
	})
}

func (c *Ctx) SendAudio(bytes []byte) {
	c.sendUpload("audio", func() (*waE2E.Message, error) {
		aud, err := c.UploadAudio(bytes)
		return &waE2E.Message{AudioMessage: aud}, err
	})
}

func (c *Ctx) SendDocument(bytes []byte, title, filename string) {
	c.sendUpload("document", func() (*waE2E.Message, error) {
		doc, err := c.UploadDocument(bytes, title, filename)
		return &waE2E.Message{DocumentMessage: doc}, err
	})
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
	c.sendUpload("sticker", func() (*waE2E.Message, error) {
		sticker, err := c.UploadSticker(bytes)
		return &waE2E.Message{StickerMessage: sticker}, err
	})
}
