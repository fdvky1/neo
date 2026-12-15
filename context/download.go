package context

import (
	stdctx "context"

	"go.mau.fi/whatsmeow"
)

func (c *Ctx) DownloadMessage(msg whatsmeow.DownloadableMessage) ([]byte, error) {
	return c.client.Download(stdctx.Background(), msg)
}
