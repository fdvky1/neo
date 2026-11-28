package misc

import (
	"fmt"
	"runtime"
	"time"

	hc "neo/context"
	"neo/core"
)

func init() { core.Default.Register(Ping) }

var Ping = &core.Command{
	Name:        "ping",
	Aliases:     []string{"test", "tes", "p"},
	Category:    "general",
	Description: "Mengecek kecepatan respons bot",
	Run: func(ctx *hc.Ctx) {
		t := ctx.Event().Info.Timestamp
		speed := time.Since(t).Milliseconds()
		ctx.Reply(fmt.Sprintf("🏓 *Pong!*\n\n⚡ Respons: %d ms\n🌐 Runtime: %s %s/%s",
			speed, runtime.Version(), runtime.GOOS, runtime.GOARCH))
	},
}
