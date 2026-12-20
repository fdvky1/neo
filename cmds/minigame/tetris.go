package minigame

import (
	"fmt"
	"os"

	hc "neo/context"
	"neo/core"
)

func init() { core.Default.Register(Tetris) }

var Tetris = &core.Command{
	Name:        "tetris",
	Aliases:     []string{"tetris"},
	Category:    "minigame",
	Description: "Mainkan Tetris di WhatsApp",
	Run: func(ctx *hc.Ctx) {
		htmlBytes, err := os.ReadFile("games/tetris.html")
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
