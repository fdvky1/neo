package general

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	hc "neo/context"
	"neo/core"
)

func init() {
	core.Default.Register(Help)
	core.Default.Register(Guide)
	core.Default.Register(List)
}

var (
	cachedMenu string
	menuOnce   sync.Once
)

// buildMenuCache generates the static portion of the help menu with a {{PREFIX}} placeholder
func buildMenuCache() {
	var sb strings.Builder

	// Categories follow registration order so the menu wording stays the same
	// across restarts; commands inside a category are sorted.
	cmds := core.Default.GetCommands()
	cats := make([]string, 0, len(cmds))
	cmdMap := make(map[string][]string, len(cmds))
	for _, cmd := range cmds {
		if cmd.Hidden {
			continue
		}
		cat := cmd.Category
		if cat == "" {
			cat = "general"
		}
		if _, seen := cmdMap[cat]; !seen {
			cats = append(cats, cat)
		}
		cmdMap[cat] = append(cmdMap[cat], cmd.Name)
	}

	for _, cat := range cats {
		names := cmdMap[cat]
		sort.Strings(names)
		sb.WriteString(fmt.Sprintf("\n*📃%s*\n", strings.ToUpper(cat)))
		for i, cmdName := range names {
			branch := "├"
			if i == len(names)-1 {
				branch = "└"
			}
			sb.WriteString(fmt.Sprintf("%s {{PREFIX}}%s\n", branch, cmdName))
		}
	}

	cachedMenu = sb.String()
}

var Help = &core.Command{
	Name:        "help",
	Aliases:     []string{"?", "h", "menu"},
	Category:    "general",
	Description: "Shows the bot's features and commands",
	Run: func(ctx *hc.Ctx) {
		loc, err := time.LoadLocation("Asia/Jakarta")
		if err != nil {
			loc = time.FixedZone("UTC+7", 7*3600)
		}

		now := time.Now().In(loc)
		hour := now.Hour()

		var greeting string
		switch {
		case hour >= 4 && hour < 12:
			greeting = "Ohayō"
		case hour >= 12 && hour < 18:
			greeting = "Konnichiwa"
		default:
			greeting = "Konbanwa"
		}

		pushName := ctx.Event().Info.PushName
		if pushName == "" {
			pushName = "User"
		}

		prefix := ctx.Prefix()
		if prefix == "" {
			prefix = "."
		}

		// Calculate the static command layout part only once
		menuOnce.Do(func() {
			buildMenuCache()
		})

		// Replace placeholder with the dynamically used prefix
		finalMenu := strings.ReplaceAll(cachedMenu, "{{PREFIX}}", prefix)

		header := fmt.Sprintf("%s *%s*👋\n📬 Need help? Here are all of my commands\n", greeting, pushName)

		ctx.Reply(header + finalMenu)
	},
}

// Guide explains how to use one command, or all of them with "guide all".
// Hidden so the /help text stays exactly as before.
var Guide = &core.Command{
	Name:        "guide",
	Aliases:     []string{"panduan", "cara", "usage"},
	Category:    "general",
	Description: "Menampilkan panduan lengkap pemakaian satu perintah",
	Usage:       "guide <perintah>",
	Example:     "guide sticker",
	Hidden:      true,
	Run: func(ctx *hc.Ctx) {
		target := strings.ToLower(ctx.Arg(0))
		if target == "" {
			ctx.Reply("📖 Ketik " + ctx.Prefix() + "guide <perintah>, contoh: " + ctx.Prefix() + "guide sticker\n\nDaftar perintah: " + ctx.Prefix() + "list")
			return
		}

		cmd := core.Default.Get(target)
		if cmd == nil {
			ctx.Reply("❓ Perintah *" + target + "* tidak ditemukan.\n\nDaftar perintah: " + ctx.Prefix() + "list")
			return
		}
		ctx.Reply(cmd.Detail(ctx.Prefix()))
	},
}

// List is the Indonesian, grouped command list with one-line descriptions.
var List = &core.Command{
	Name:        "list",
	Aliases:     []string{"daftar", "commands"},
	Category:    "general",
	Description: "Menampilkan daftar perintah beserta kegunaannya",
	Hidden:      true,
	Run: func(ctx *hc.Ctx) {
		cmds := core.Default.GetCommands()
		cats := make([]string, 0, len(cmds))
		byCat := make(map[string][]*core.Command, len(cmds))
		for _, cmd := range cmds {
			if cmd.Hidden {
				continue
			}
			cat := cmd.Category
			if cat == "" {
				cat = "general"
			}
			if _, seen := byCat[cat]; !seen {
				cats = append(cats, cat)
			}
			byCat[cat] = append(byCat[cat], cmd)
		}

		var b strings.Builder
		b.WriteString("📚 *Daftar perintah*\n")
		for _, cat := range cats {
			fmt.Fprintf(&b, "\n*%s*\n", strings.ToUpper(cat))
			for _, cmd := range byCat[cat] {
				fmt.Fprintf(&b, "• %s%s — %s\n", ctx.Prefix(), cmd.Name, cmd.Description)
			}
		}
		b.WriteString("\nKetik " + ctx.Prefix() + "guide <perintah> untuk contoh pemakaian.")
		ctx.Reply(b.String())
	},
}
