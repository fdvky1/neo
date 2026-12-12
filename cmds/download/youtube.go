package download

import (
	"regexp"
	"strings"

	"neo/api"
	hc "neo/context"
	"neo/core"
	"neo/helper"
)

var ytURLRegex = regexp.MustCompile(`(?i)(?:youtube\.com\/(?:[^\/]+\/.+\/|(?:v|e(?:mbed)?)\/|.*[?&]v=)|youtu\.be\/|youtube\.com\/shorts\/)([^"&?\/\s]{11})`)

func init() {
	core.Default.Register(YouTube)
	core.Default.Use(handleYTReply)
}

// handleYTReply catches a bare format code replied to any message while the
// sender still has an active /yt/query or /fb format picker.
func handleYTReply(ctx *hc.Ctx) bool {
	if ctx.Cmd() != "" || hc.GetQuotedStanzaID(ctx.Message()) == "" {
		return false
	}

	result, ok := api.GetFormats(ctx.ChatJID().String(), ctx.SenderJID().String())
	if !ok {
		return false
	}

	formatID := strings.TrimSpace(hc.ParseMessageText(ctx.Event()))
	if formatID == "" || !result.HasFormatID(formatID) {
		return false
	}

	helper.SendSelectedFormat(ctx, result, formatID, result.Title)
	return true
}

var YouTube = &core.Command{
	Name:        "youtube",
	Aliases:     []string{"yt", "ytdl"},
	Category:    "download",
	Description: "Mengunduh video atau audio YouTube",
	Usage:       "yt <link youtube>",
	Example:     "yt https://youtu.be/dQw4w9WgXcQ",
	Guide: "Link video biasa menampilkan daftar format untuk dipilih.\n" +
		"Link *playlist* menampilkan 10 video per halaman; balas *next*/*prev* " +
		"untuk berpindah halaman dan *mp3*/*mp4* untuk mengunduh seluruh halaman.",
	Run: func(ctx *hc.Ctx) {
		url := ctx.Arg(0)
		if url == "" {
			ctx.Usage("Link YouTube belum dikirim.")
			return
		}

		// A playlist link goes to the playlist picker instead of failing the
		// single-video format lookup.
		if isPlaylistURL(url) {
			showPlaylistPage(ctx, url, 1)
			return
		}

		if !ytURLRegex.MatchString(url) {
			ctx.Usage("Link YouTube tidak valid: " + url)
			return
		}

		ctx.Send("🔎 Mengambil daftar format...")
		var res api.YtDownloadResult
		if err := api.Default().Get("/yt/query", map[string]string{"url": url}, &res); err != nil {
			ctx.Reply("❌ Gagal mengambil data video: " + err.Error())
			return
		}

		if len(res.VideoFormats)+len(res.AudioFormats) == 0 {
			ctx.Reply("❌ Tidak ada format yang bisa diunduh untuk video ini.")
			return
		}

		helper.SendFormatPicker(ctx, &res)
	},
}
