package minigame

import (
	"fmt"
	"os"

	hc "neo/context"
	"neo/core"
)

func init() { core.Default.Register(Game2048) }

var Game2048 = &core.Command{
	Name:        "2048",
	Aliases:     []string{"2048"},
	Category:    "minigame",
	Description: "Mainkan 2048 di WhatsApp",
	Run: func(ctx *hc.Ctx) {
		htmlBytes, err := os.ReadFile("games/2048.html")
		if err != nil {
			ctx.Reply(fmt.Sprintf("❌ Gagal membuka game: %v", err))
			return
		}
		_, err = ctx.SendInteractiveHTML(string(htmlBytes))
		if err != nil {
			ctx.Reply(fmt.Sprintf("❌ Gagal mengirim game: %v", err))
		}
	},
}
