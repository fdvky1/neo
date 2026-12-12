package context

import (
	"fmt"

	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
)

// ResendMessage re-sends the content of a stored message as a normal message,
// without the view-once or ephemeral wrapper it may have arrived in. Media is
// downloaded and uploaded again, because the original URL may have expired.
//
// prefix is prepended to text and to media captions; it may be empty.
func (c *Ctx) ResendMessage(m *waE2E.Message, prefix string) error {
	m = UnwrapMessage(m)
	if m == nil {
		return fmt.Errorf("pesan kosong")
	}

	switch {
	case m.GetConversation() != "":
		c.Send(prefix + m.GetConversation())
		return nil
	case m.GetExtendedTextMessage() != nil:
		c.Send(prefix + m.GetExtendedTextMessage().GetText())
		return nil
	case m.GetImageMessage() != nil:
		data, err := c.DownloadMessage(m.GetImageMessage())
		if err != nil {
			return err
		}
		c.SendImage(data, prefix+m.GetImageMessage().GetCaption())
		return nil
	case m.GetVideoMessage() != nil:
		data, err := c.DownloadMessage(m.GetVideoMessage())
		if err != nil {
			return err
		}
		c.SendVideo(data, prefix+m.GetVideoMessage().GetCaption())
		return nil
	case m.GetAudioMessage() != nil:
		data, err := c.DownloadMessage(m.GetAudioMessage())
		if err != nil {
			return err
		}
		if prefix != "" {
			c.Send(prefix)
		}
		c.SendAudio(data)
		return nil
	case m.GetDocumentMessage() != nil:
		doc := m.GetDocumentMessage()
		data, err := c.DownloadMessage(doc)
		if err != nil {
			return err
		}
		filename := doc.GetFileName()
		if filename == "" {
			filename = "document"
		}
		c.SendDocument(data, doc.GetTitle(), filename)
		return nil
	case m.GetStickerMessage() != nil:
		data, err := c.DownloadMessage(m.GetStickerMessage())
		if err != nil {
			return err
		}
		c.SendSticker(data)
		return nil
	default:
		return fmt.Errorf("jenis pesan tidak didukung")
	}
}
