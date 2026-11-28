package context

import (
	stdctx "context"
	"fmt"

	"go.mau.fi/whatsmeow"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
)

func (c *Ctx) Download() ([]byte, error) {
	return c.download(c.message)
}

func (c *Ctx) DownloadQuoted() ([]byte, error) {
	if quoted := GetQuotedMessage(c.event.Message); quoted != nil {
		return c.download(quoted)
	}
	return nil, fmt.Errorf("tidak ada pesan yang dibalas")
}

func (c *Ctx) DownloadMessage(msg whatsmeow.DownloadableMessage) ([]byte, error) {
	return c.client.Download(stdctx.Background(), msg)
}

func (c *Ctx) download(msg *waE2E.Message) ([]byte, error) {
	media := getDownloadable(msg)
	if media == nil {
		return nil, fmt.Errorf("pesan tidak berisi media yang bisa diunduh")
	}
	return c.DownloadMessage(media)
}

func getDownloadable(m *waE2E.Message) whatsmeow.DownloadableMessage {
	switch {
	case m.GetImageMessage() != nil:
		return m.GetImageMessage()
	case m.GetVideoMessage() != nil:
		return m.GetVideoMessage()
	case m.GetAudioMessage() != nil:
		return m.GetAudioMessage()
	case m.GetDocumentMessage() != nil:
		return m.GetDocumentMessage()
	case m.GetStickerMessage() != nil:
		return m.GetStickerMessage()
	default:
		return nil
	}
}
