package minigame

import (
	"fmt"
	"os"

	hc "neo/context"
	"neo/core"
)

func init() { core.Default.Register(Minesweeper) }

var Minesweeper = &core.Command{
	Name:        "minesweeper",
	Aliases:     []string{"minesweeper", "ms"},
	Category:    "minigame",
	Description: "Mainkan Minesweeper di WhatsApp",
	Run: func(ctx *hc.Ctx) {
		htmlBytes, err := os.ReadFile("games/minesweeper.html")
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
