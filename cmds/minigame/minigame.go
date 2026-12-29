// Package minigame sends the HTML games in games/ as interactive messages.
//
// UNMAINTAINED: WhatsApp no longer renders interactive (rich HTML) messages,
// so this package is disabled in cmds/register.go and needs no upkeep. It is
// kept, not deleted, in case WhatsApp allows interactive messages again; to
// revive it, uncomment the import in cmds/register.go and test on a real phone.
package minigame

import (
	"os"

	hc "neo/context"
	"neo/core"
)

func init() {
	core.Default.Register(
		game("2048", "2048"),
		game("tetris", "Tetris"),
		game("minesweeper", "Minesweeper"),
	)
}

// game builds the command that sends games/<name>.html.
func game(name, title string) *core.Command {
	return &core.Command{
		Name:        name,
		Category:    "minigame",
		Description: "Mainkan " + title + " di WhatsApp",
		Run: func(ctx *hc.Ctx) {
			html, err := os.ReadFile("games/" + name + ".html")
			if err != nil {
				ctx.Reply("❌ Gagal membuka game: " + err.Error())
				return
			}
			if _, err := ctx.SendInteractiveHTML(string(html)); err != nil {
				ctx.Reply("❌ Gagal mengirim game: " + err.Error())
			}
		},
	}
}
