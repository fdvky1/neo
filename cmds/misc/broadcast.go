package misc

import (
	"context"
	"fmt"
	"time"

	"neo/broadcast"
	hc "neo/context"
	"neo/core"
)

func init() { core.Default.Register(Broadcast) }

// Broadcast messages every recorded chat. Users and groups: with -g, groups only.
var Broadcast = &core.Command{
	Name:        "broadcast",
	Aliases:     []string{"bc"},
	Category:    "owner",
	Description: "Mengirim satu pesan ke semua grup dan pengguna yang tercatat",
	Usage:       "broadcast [-g] <pesan>",
	Example:     "broadcast -g Pengumuman: bot akan maintenance malam ini",
	Guide: "Tanpa `-g` pesan dikirim ke semua grup dan pengguna di database.\n" +
		"Dengan `-g` hanya ke grup. Hanya bisa dipakai dari akun bot sendiri.",
	Run: runBroadcast,
}

func runBroadcast(ctx *hc.Ctx) {
	// The target list can be thousands of chats long: one fan-out per mistake
	// is enough to get the number banned, so only the account itself may run it.
	if !ctx.IsFromMe() {
		ctx.Reply("⚠️ Perintah ini hanya bisa dijalankan dari akun bot sendiri.")
		return
	}

	opts, text := broadcast.ParseFlag(ctx.Arguments())
	if text == "" {
		ctx.Usage("Pesan tidak boleh kosong.")
		return
	}

	groups, users := broadcast.Counts()
	targets := groups
	if !opts.GroupOnly {
		targets += users
	}
	if targets == 0 {
		ctx.Reply("Tidak ada tujuan broadcast di database.")
		return
	}

	if !broadcast.TryLock() {
		ctx.Reply("Broadcast lain sedang berjalan.")
		return
	}
	defer broadcast.Unlock()

	scope := "grup dan pengguna"
	if opts.GroupOnly {
		scope = "grup"
	}
	ctx.Send(fmt.Sprintf("📣 Mengirim ke %d %s (~%d detik)…", targets, scope, targets))

	start := time.Now()
	res := broadcast.Send(context.Background(), ctx.Client(), text, opts, nil)
	summary := fmt.Sprintf("✅ Broadcast selesai dalam %s\nTerkirim: %d\nGagal: %d",
		time.Since(start).Round(time.Second), res.Sent, res.Failed)
	if res.Skipped > 0 {
		summary += fmt.Sprintf("\nDilewati (JID tidak valid): %d", res.Skipped)
	}
	if res.Paused > 0 {
		summary += fmt.Sprintf("\n⏸️ Rate limit: %dx, tiap kali jeda %s", res.Paused, broadcast.Pause())
	}
	ctx.Send(summary)
}
