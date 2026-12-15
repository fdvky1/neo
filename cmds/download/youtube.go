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

type ytMode int

const (
	ytModePicker ytMode = iota
	ytModeAudio
	ytModeVideo
)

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

	formatID := strings.TrimSpace(hc.ParseMessageText(ctx.Event()))
	if formatID == "" {
		return false
	}

	// Only the first valid reply wins: TakeFormats removes the session
	// atomically, so a concurrent reply that lost the race is ignored.
	chat, sender := ctx.ChatJID().String(), ctx.SenderJID().String()
	session, ok := api.TakeFormats(chat, sender, formatID)
	if !ok {
		return false
	}

	helper.SendSelectedFormat(ctx, session, formatID)
	return true
}

var YouTube = &core.Command{
	Name:        "youtube",
	Aliases:     []string{"yt", "ytdl", "ytmp3", "ytmp4"},
	Category:    "download",
	Description: "Mengunduh video atau audio YouTube",
	Usage:       "yt <link youtube>",
	Example:     "yt https://youtu.be/dQw4w9WgXcQ",
	Guide: "Link video biasa menampilkan daftar format untuk dipilih.\n" +
		"Alias *ytmp3* langsung mengunduh audio m4a terbaik, *ytmp4* video terbaik.\n" +
		"Tambahkan *--doc* atau *-d* untuk mengirim hasilnya sebagai dokumen.\n" +
		"Link *playlist* menampilkan 10 video per halaman; balas *next*/*prev* " +
		"untuk berpindah halaman dan *mp3*/*mp4* untuk mengunduh seluruh halaman.",
	Run: func(ctx *hc.Ctx) {
		mode := ytModePicker
		switch ctx.Cmd() {
		case "ytmp3":
			mode = ytModeAudio
		case "ytmp4":
			mode = ytModeVideo
		}
		runYouTube(ctx, ctx.Arg(0), mode)
	},
}

func runYouTube(ctx *hc.Ctx, url string, mode ytMode) {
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
	res, err := api.Default().YTQuery(url)
	if err != nil {
		ctx.Reply("❌ Gagal mengambil data video: " + err.Error())
		return
	}

	if len(res.VideoFormats)+len(res.AudioFormats) == 0 {
		ctx.Reply("❌ Tidak ada format yang bisa diunduh untuk video ini.")
		return
	}

	switch mode {
	case ytModeAudio:
		chosen, ok := res.BestAudioM4A()
		if !ok {
			ctx.Reply("❌ Tidak ada format audio yang bisa diunduh untuk video ini.")
			return
		}
		if err := downloadAndSend(ctx, res.Title, chosen); err != nil {
			ctx.Reply("❌ Gagal mengunduh: " + err.Error())
		}
	case ytModeVideo:
		chosen, ok := res.BestVideo()
		if !ok {
			ctx.Reply("❌ Tidak ada format video yang bisa diunduh untuk video ini.")
			return
		}
		if err := downloadAndSend(ctx, res.Title, chosen); err != nil {
			ctx.Reply("❌ Gagal mengunduh: " + err.Error())
		}
	default:
		helper.SendFormatPicker(ctx, res)
	}
}

// downloadAndSend fetches a YouTube format and sends it through SendMedia,
// which picks video/audio/document based on MIME and the --doc flag.
func downloadAndSend(ctx *hc.Ctx, title string, chosen api.YtFormat) error {
	data, mime, err := api.Download(chosen.URL)
	if err != nil {
		return err
	}
	helper.SendMedia(ctx, data, mime, title)
	return nil
}
