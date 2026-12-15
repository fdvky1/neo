package download

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"neo/api"
	hc "neo/context"
	"neo/core"
)

func init() {
	core.Default.Register(Playlist)
	core.Default.Use(playlistMiddleware)
}

var (
	playlistURLRegex = regexp.MustCompile(`(?i)(?:youtube\.com|youtu\.be)\/.*[?&]list=([a-zA-Z0-9_-]+)`)
	// A URL that names a single video (v=... or youtu.be/<id>) is a video,
	// even when it also carries a list= from the playlist it was opened in.
	singleVideoRegex = regexp.MustCompile(`(?i)(?:[?&]v=|youtu\.be\/)[a-zA-Z0-9_-]{11}`)
)

// playlistKind is what the user asked to download from the current page.
type playlistKind int

const (
	kindMP3 playlistKind = iota // audio as a document
	kindMP4                     // video, sent as a normal video
)

// isPlaylistURL reports whether a URL points at a YouTube playlist rather than
// a single video.
func isPlaylistURL(url string) bool {
	return playlistURLRegex.MatchString(url) && !singleVideoRegex.MatchString(url)
}

// Playlist downloads every video on a YouTube playlist page. The bot shows the
// first page, the user replies "next"/"prev" to browse and "mp3"/"mp4" to
// download the whole page as audio (document) or video.
var Playlist = &core.Command{
	Name:        "playlist",
	Aliases:     []string{"ytplaylist", "yta", "playlistdl"},
	Category:    "download",
	Description: "Mengunduh semua video dalam satu halaman playlist YouTube",
	Usage:       "playlist <link playlist>",
	Example:     "playlist https://www.youtube.com/playlist?list=PLxxxxxxxx",
	Guide: "Bot menampilkan 10 video pertama. Balas *next* untuk halaman " +
		"berikutnya atau *prev* untuk kembali.\n" +
		"Balas *mp3* untuk mengunduh audio halaman ini sebagai dokumen, atau " +
		"*mp4* untuk mengunduh videonya. *cancel* menghentikan pemilihan.\n" +
		"Tambahkan *--doc* atau *-d* agar hasil *mp4* juga dikirim sebagai dokumen.",
	Run: runPlaylist,
}

func runPlaylist(ctx *hc.Ctx) {
	url := ctx.Arg(0)
	if url == "" {
		ctx.Usage("Link playlist belum dikirim.")
		return
	}
	if !playlistURLRegex.MatchString(url) {
		ctx.Usage("Link playlist tidak valid: " + url)
		return
	}
	showPlaylistPage(ctx, url, 1)
}

// showPlaylistPage fetches one page and renders the picker.
func showPlaylistPage(ctx *hc.Ctx, url string, page int) {
	ctx.Send("🔎 Mengambil playlist halaman " + fmt.Sprint(page) + "...")

	res, err := api.Default().PlaylistPage(url, page)
	if err != nil {
		ctx.Reply("❌ Gagal mengambil playlist: " + err.Error())
		return
	}
	if len(res.Videos) == 0 {
		ctx.Reply("❌ Playlist ini tidak berisi video yang bisa diunduh.")
		return
	}

	chat, sender := ctx.ChatJID().String(), ctx.SenderJID().String()
	id, _ := ctx.SendTextID(playlistCaption(res))
	if old, ok := api.GetPlaylistSession(chat, sender); ok && old.MessageID != "" {
		ctx.RevokeMessage(old.MessageID)
	}
	api.SetPlaylistSession(chat, sender, url, res.Page, res, ctx.DocumentOnly(), id)
	time.AfterFunc(api.SessionTTL, func() {
		if api.ClearPlaylistSessionIf(chat, sender, id) && id != "" {
			ctx.RevokeMessage(id)
		}
	})
}

// playlistCaption renders the page listing and the reply instructions.
func playlistCaption(res *api.YtPlaylistResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "🎬 *%s*\n", res.Title)
	if res.Author != "" {
		fmt.Fprintf(&b, "👤 %s\n", res.Author)
	}
	fmt.Fprintf(&b, "📄 Halaman %d/%d · %d video\n\n", res.Page, res.TotalPages, res.TotalVideos)

	for i, v := range res.Videos {
		duration := v.DurationText
		if duration == "" && v.Duration > 0 {
			duration = fmt.Sprintf("%d:%02d", v.Duration/60, v.Duration%60)
		}
		line := fmt.Sprintf("%d. %s", i+1, v.Title)
		if duration != "" {
			line += " (" + duration + ")"
		}
		b.WriteString(line + "\n")
	}

	b.WriteString("\nBalas *next* untuk halaman berikutnya")
	if res.HasPrevPage {
		b.WriteString(", *prev* untuk sebelumnya")
	}
	b.WriteString(".\nBalas *mp3* (audio, dokumen) atau *mp4* (video) untuk mengunduh " +
		"semua di halaman ini, *cancel* untuk berhenti.")
	return b.String()
}

// playlistMiddleware handles the next/prev/mp3/mp4/cancel replies while a
// playlist picker is open. The session is per sender, so bare replies from
// someone who never opened a playlist are left alone, and commands are never
// intercepted.
func playlistMiddleware(ctx *hc.Ctx) bool {
	if ctx.Cmd() != "" {
		return false
	}
	chat, sender := ctx.ChatJID().String(), ctx.SenderJID().String()
	session, ok := api.GetPlaylistSession(chat, sender)
	if !ok {
		return false
	}

	action := strings.ToLower(strings.TrimSpace(hc.ParseMessageText(ctx.Event())))
	switch action {
	case "next", "prev", "back":
		page := session.Page
		if action == "next" {
			if !session.Result.HasNextPage {
				ctx.Reply("📄 Sudah di halaman terakhir.")
				return true
			}
			page++
		} else {
			if page <= 1 {
				ctx.Reply("📄 Sudah di halaman pertama.")
				return true
			}
			page--
		}
		showPlaylistPage(ctx, session.URL, page)
		return true
	case "mp3", "audio", "mp4", "video":
		api.ClearPlaylistSession(chat, sender)
		kind := kindMP3
		if action == "mp4" || action == "video" {
			kind = kindMP4
		}
		if session.DocumentOnly {
			ctx.SetDocumentOnly(true)
		}
		if session.MessageID != "" {
			label := "video"
			if kind == kindMP3 {
				label = "audio"
			}
			ctx.EditText(session.MessageID, fmt.Sprintf("📥 Sedang mengunduh %d %s dari halaman %d...",
				len(session.Result.DownloadableVideos()), label, session.Result.Page))
		}
		downloadPlaylistPage(ctx, session.Result, kind)
		return true
	case "cancel", "batal", "no", "tidak":
		api.ClearPlaylistSession(chat, sender)
		ctx.Reply("❌ Pemilihan playlist dibatalkan.")
		return true
	default:
		return false
	}
}

// downloadPlaylistPage downloads and sends every video on the page one at a
// time. Each item is fully downloaded and sent before the next starts, so the
// loop itself paces the requests; a single failure does not stop the rest.
func downloadPlaylistPage(ctx *hc.Ctx, res *api.YtPlaylistResult, kind playlistKind) {
	videos := res.DownloadableVideos()
	if len(videos) == 0 {
		ctx.Reply("❌ Tidak ada video yang bisa diunduh di halaman ini.")
		return
	}

	label := "video"
	if kind == kindMP3 {
		label = "audio"
		// Playlist audio is always a document batch, not playable voice notes.
		ctx.SetDocumentOnly(true)
	}
	failed := 0
	for i, video := range videos {
		if err := downloadPlaylistItem(ctx, video, kind); err != nil {
			failed++
			ctx.Send(fmt.Sprintf("❌ Video %d (%s) gagal: %v", i+1, video.Title, err))
		}
	}

	summary := fmt.Sprintf("✅ Selesai: %d %s terkirim", len(videos)-failed, label)
	if failed > 0 {
		summary += fmt.Sprintf(", %d gagal", failed)
	}
	ctx.Send(summary)
}

// downloadPlaylistItem fetches one entry as audio or video and sends it,
// reusing the same best-format + download path as the single-video picker.
func downloadPlaylistItem(ctx *hc.Ctx, video api.YtPlaylistVideo, kind playlistKind) error {
	query, err := api.Default().YTQuery(video.URL)
	if err != nil {
		return err
	}
	title := query.Title
	if title == "" {
		title = video.Title
	}

	time.Sleep(2 * time.Second) //Delay for avoid 403

	if kind == kindMP3 {
		// Prefer the best m4a stream (YouTube offers several); WhatsApp plays
		// m4a directly, so no mp3 conversion is needed.
		chosen, ok := query.BestAudioM4A()
		if !ok {
			return fmt.Errorf("tidak ada format audio")
		}
		return downloadAndSend(ctx, title, chosen)
	}

	chosen, ok := query.BestVideo()
	if !ok {
		return fmt.Errorf("tidak ada format video")
	}
	return downloadAndSend(ctx, title, chosen)
}
