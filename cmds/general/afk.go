package general

import (
	"fmt"
	"strings"

	hc "neo/context"
	"neo/core"
	"neo/database"

	waTypes "go.mau.fi/whatsmeow/types"
)

func init() {
	core.Default.Register(AFK)
	core.Default.Use(afkMiddleware)
}

// AFK marks the sender as away. While away, anyone who mentions them or
// replies to them gets their reason automatically, and the next message they
// send clears the state.
var AFK = &core.Command{
	Name:        "afk",
	Aliases:     []string{"brb"},
	Category:    "general",
	Description: "Menandai diri sedang away (AFK) beserta alasannya",
	Usage:       "afk <alasan>",
	Example:     "afk makan dulu",
	Guide: "Setelah AFK, orang yang mention atau membalas pesanmu akan mendapat " +
		"balasan otomatis berisi alasan. Kirim pesan apa pun untuk kembali aktif.\n" +
		"Tanpa perintah pun bisa: cukup ketik `brb <alasan>`.",
	Run: func(ctx *hc.Ctx) {
		setAFK(ctx, ctx.FullArgs())
	},
}

// setAFK stores the away state and confirms it.
func setAFK(ctx *hc.Ctx, reason string) {
	reason = strings.TrimSpace(reason)
	jid, lid := hc.Identities(ctx.Event())
	database.SetAFK(jid, lid, ctx.Event().Info.PushName, true, reason)

	name := hc.SenderName(ctx.Event())
	text := fmt.Sprintf("💤 *%s* sedang AFK", name)
	if reason != "" {
		text += "\n📝 Alasan: " + reason
	}
	ctx.Reply(text)
}

// afkMiddleware implements the bare "brb ..." trigger, the automatic
// "welcome back" when an away user speaks, and the notice when an away user is
// mentioned or replied to.
func afkMiddleware(ctx *hc.Ctx) bool {
	// The bot's own messages (including its replies) must not set or clear
	// anyone's AFK state.
	if ctx.IsFromMe() {
		return false
	}

	text := strings.TrimSpace(hc.ParseMessageText(ctx.Event()))
	if text == "" {
		return false
	}

	// Bare "brb <reason>" enters AFK mode without a prefix.
	if reason, ok := parseBRB(text); ok {
		setAFK(ctx, reason)
		return true
	}

	// Any message from an away user means they are back. Commands count too:
	// someone who runs /sticker is clearly present. The AFK command itself is
	// the exception, so re-running it does not first announce "welcome back".
	if !isAFKCommand(ctx.Cmd()) {
		jid, lid := hc.Identities(ctx.Event())
		if state := database.LoadAFK(jid, lid); state.Enabled {
			database.SetAFK(jid, lid, ctx.Event().Info.PushName, false, "")
			ctx.Reply("👋 Selamat datang kembali, *" + hc.SenderName(ctx.Event()) + "*!")
		}
	}

	// A command reply should run the command, not also print an AFK notice.
	if ctx.Cmd() == "" {
		notifyAFKMentions(ctx)
	}
	return false
}

func isAFKCommand(cmd string) bool {
	return cmd == "afk" || cmd == "brb"
}

// parseBRB matches a bare "brb" word at the start of the text, optionally
// followed by a reason.
func parseBRB(text string) (string, bool) {
	lower := strings.ToLower(text)
	if lower == "brb" {
		return "", true
	}
	if strings.HasPrefix(lower, "brb ") || strings.HasPrefix(lower, "brb\t") {
		return strings.TrimSpace(text[len("brb"):]), true
	}
	return "", false
}

// notifyAFKMentions replies with the reason of every mentioned or quoted
// sender who is away.
func notifyAFKMentions(ctx *hc.Ctx) {
	info := hc.GetContextInfo(ctx.Message())
	if info == nil {
		return
	}

	var targets []waTypes.JID
	seen := map[string]bool{}
	add := func(raw string) {
		jid, ok := hc.ParseJID(raw)
		if !ok {
			return
		}
		jid = jid.ToNonAD()
		if seen[jid.String()] {
			return
		}
		seen[jid.String()] = true
		targets = append(targets, jid)
	}
	for _, raw := range info.GetMentionedJID() {
		add(raw)
	}
	add(info.GetParticipant())

	for _, target := range targets {
		// A mention may be a phone number or a LID; the user row may have been
		// recorded under either, so match both columns.
		state, name := database.LoadAFKAny(target.String())
		if !state.Enabled {
			continue
		}
		if name == "" {
			name = "+" + target.User
		}
		text := fmt.Sprintf("💤 *%s* sedang AFK", name)
		if state.Reason != "" {
			text += "\n📝 Alasan: " + state.Reason
		}
		ctx.Reply(text)
	}
}
