package group

import (
	"fmt"
	"strings"

	hc "neo/context"
	"neo/core"
	"neo/database"
)

// greetingOption maps the user-facing feature names to the greeting switches.
type greetingOption struct {
	welcome bool
	leave   bool
}

// welcomePtr returns the switch value to write, or nil when this option does
// not touch it. Passing nil is what lets /enable welcome leave `leave` alone.
func (o greetingOption) welcomePtr(on ...bool) *bool {
	if !o.welcome {
		return nil
	}
	value := true
	if len(on) > 0 {
		value = on[0]
	}
	return &value
}

func (o greetingOption) leavePtr(on ...bool) *bool {
	if !o.leave {
		return nil
	}
	value := true
	if len(on) > 0 {
		value = on[0]
	}
	return &value
}

func (o greetingOption) label() string {
	var parts []string
	if o.welcome {
		parts = append(parts, "welcome")
	}
	if o.leave {
		parts = append(parts, "leave")
	}
	return strings.Join(parts, "* dan *")
}

// parseGreetingOption resolves a /enable or /disable argument.
func parseGreetingOption(arg string) (greetingOption, bool) {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "welcome", "greeting", "sambutan":
		return greetingOption{welcome: true}, true
	case "leave", "keluar":
		return greetingOption{leave: true}, true
	case "both", "semua", "all":
		return greetingOption{welcome: true, leave: true}, true
	default:
		return greetingOption{}, false
	}
}

// greetingStatus replies with the group's current greeting configuration.
func greetingStatus(ctx *hc.Ctx) {
	cfg := database.LoadGreeting(ctx.ChatJID().String())
	prefix := ctx.Prefix()
	if prefix == "" {
		prefix = "."
	}
	ctx.Reply(fmt.Sprintf(`📋 *Status greeting grup*
Welcome: %s
Leave: %s

Ubah dengan:
%senable welcome|leave|both
%sdisable welcome|leave|both
%sset welcome|leave <teks>`, onOff(cfg.Welcome), onOff(cfg.Leave), prefix, prefix, prefix))
}

func onOff(v bool) string {
	if v {
		return "aktif ✅"
	}
	return "nonaktif ❌"
}

var enableCmd = &core.Command{
	Name:        "enable",
	Aliases:     []string{"on", "aktifkan"},
	Description: "Menyalakan fitur grup (welcome/leave)",
	Category:    "Group",
	Usage:       "enable <welcome|leave|both>",
	Example:     "enable welcome",
	Permissions: []core.Permission{core.PermissionGroupOnly, core.PermissionGroupAdmin},
	Guide: "`welcome` mengirim kartu sambutan saat ada member baru, " +
		"`leave` mengirim kartu perpisahan saat member keluar. " +
		"Teksnya bisa diubah dengan `set welcome|leave <teks>`.",
	Run: func(ctx *hc.Ctx) {
		arg := ctx.Arg(0)
		if strings.EqualFold(arg, "status") {
			greetingStatus(ctx)
			return
		}
		if arg == "" {
			ctx.Usage("Fitur yang mau dinyalakan belum disebut.")
			return
		}
		opt, ok := parseGreetingOption(arg)
		if !ok {
			ctx.Usage("Fitur *" + arg + "* tidak dikenal.")
			return
		}

		database.SetGreetingEnabled(ctx.ChatJID().String(), opt.welcomePtr(), opt.leavePtr())
		ctx.Reply("✅ Greeting *" + opt.label() + "* dinyalakan.")
	},
}

var disableCmd = &core.Command{
	Name:        "disable",
	Aliases:     []string{"off", "matikan"},
	Description: "Mematikan fitur grup (welcome/leave)",
	Category:    "Group",
	Usage:       "disable <welcome|leave|both>",
	Example:     "disable leave",
	Permissions: []core.Permission{core.PermissionGroupOnly, core.PermissionGroupAdmin},
	Guide:       "Kebalikan dari `enable`; statusnya bisa dicek dengan `status greeting`.",
	Run: func(ctx *hc.Ctx) {
		arg := ctx.Arg(0)
		if strings.EqualFold(arg, "status") {
			greetingStatus(ctx)
			return
		}
		if arg == "" {
			ctx.Usage("Fitur yang mau dimatikan belum disebut.")
			return
		}
		opt, ok := parseGreetingOption(arg)
		if !ok {
			ctx.Usage("Fitur *" + arg + "* tidak dikenal.")
			return
		}

		database.SetGreetingEnabled(ctx.ChatJID().String(), opt.welcomePtr(false), opt.leavePtr(false))
		ctx.Reply("🛑 Greeting *" + opt.label() + "* dimatikan.")
	},
}

var setCmd = &core.Command{
	Name:        "set",
	Aliases:     []string{"atur", "setting"},
	Description: "Mengubah teks greeting welcome/leave",
	Category:    "Group",
	Usage:       "set <welcome|leave> <teks>",
	Example:     "set welcome Halo @%number%, selamat datang di %subject%!",
	Permissions: []core.Permission{core.PermissionGroupOnly, core.PermissionGroupAdmin},
	Guide: "Placeholder yang tersedia: `%number%`/`%user%` (nomor member), " +
		"`%subject%` (nama grup). Awali dengan `@%number%` agar member di-mention. " +
		"Tanpa teks, teks kembali ke bawaan.",
	Run: func(ctx *hc.Ctx) {
		arg := strings.ToLower(ctx.Arg(0))
		text := strings.TrimSpace(strings.Join(ctx.Arguments()[min(1, len(ctx.Arguments())):], " "))
		jid := ctx.ChatJID().String()

		switch arg {
		case "welcome", "sambutan":
			database.SetGreetingText(jid, "welcome_text", text)
			if text == "" {
				ctx.Reply("↩️ Teks welcome dikembalikan ke bawaan.")
				return
			}
			ctx.Reply("✅ Teks welcome diperbarui.")
		case "leave", "keluar":
			database.SetGreetingText(jid, "leave_text", text)
			if text == "" {
				ctx.Reply("↩️ Teks leave dikembalikan ke bawaan.")
				return
			}
			ctx.Reply("✅ Teks leave diperbarui.")
		case "status":
			greetingStatus(ctx)
		default:
			ctx.Usage("Pilih *welcome* atau *leave*.")
		}
	},
}

var statusCmd = &core.Command{
	Name:        "status",
	Aliases:     []string{"stat"},
	Description: "Menampilkan status fitur grup",
	Category:    "Group",
	Usage:       "status [greeting]",
	Example:     "status greeting",
	Permissions: []core.Permission{core.PermissionGroupOnly},
	Run: func(ctx *hc.Ctx) {
		if len(ctx.Arguments()) > 0 && !strings.EqualFold(ctx.Arg(0), "greeting") {
			ctx.Reply("Status yang dikenal: *greeting*.")
			return
		}
		greetingStatus(ctx)
	},
}

func init() {
	core.Default.Register(enableCmd, disableCmd, setCmd, statusCmd)
}
