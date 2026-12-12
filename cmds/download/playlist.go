package download

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"neo/api"
	hc "neo/context"
	"neo/core"
	"neo/helper"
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

// playlistDelay spaces out the per-video requests (a /yt/query + download each)
// so a whole page does not burst the API and get rate limited.
const playlistDelay = time.Second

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
		"*mp4* untuk mengunduh videonya. *cancel* menghentikan pemilihan.",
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

	var res api.YtPlaylistResult
	if err := api.Default().Get("/yt/playlist", map[string]string{
		"url":  url,
		"page": fmt.Sprint(page),
	}, &res); err != nil {
		ctx.Reply("❌ Gagal mengambil playlist: " + err.Error())
		return
	}
	if len(res.Videos) == 0 {
		ctx.Reply("❌ Playlist ini tidak berisi video yang bisa diunduh.")
		return
	}

	api.SetPlaylistSession(ctx.ChatJID().String(), ctx.SenderJID().String(), url, res.Page, &res)
	ctx.Send(playlistCaption(&res))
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
	session, ok := api.GetPlaylistSession(ctx.ChatJID().String(), ctx.SenderJID().String())
	if !ok {
		return false
	}

	action := strings.ToLower(strings.TrimSpace(hc.ParseMessageText(ctx.Event())))
	switch action {
	case "next":
		if !session.Result.HasNextPage {
			ctx.Reply("📄 Sudah di halaman terakhir.")
			return true
		}
		showPlaylistPage(ctx, session.URL, session.Page+1)
		return true
	case "prev", "back":
		if session.Page <= 1 {
			ctx.Reply("📄 Sudah di halaman pertama.")
			return true
		}
		showPlaylistPage(ctx, session.URL, session.Page-1)
		return true
	case "mp3", "audio":
		api.ClearPlaylistSession(ctx.ChatJID().String(), ctx.SenderJID().String())
		downloadPlaylistPage(ctx, session.Result, kindMP3)
		return true
	case "mp4", "video":
		api.ClearPlaylistSession(ctx.ChatJID().String(), ctx.SenderJID().String())
		downloadPlaylistPage(ctx, session.Result, kindMP4)
		return true
	case "cancel", "batal", "no", "tidak":
		api.ClearPlaylistSession(ctx.ChatJID().String(), ctx.SenderJID().String())
		ctx.Reply("❌ Pemilihan playlist dibatalkan.")
		return true
	default:
		return false
	}
}

// downloadPlaylistPage downloads and sends every video on the page one at a
// time, with a short delay between entries. A single failure is reported and
// does not stop the rest.
func downloadPlaylistPage(ctx *hc.Ctx, res *api.YtPlaylistResult, kind playlistKind) {
	videos := res.DownloadableVideos()
	if len(videos) == 0 {
		ctx.Reply("❌ Tidak ada video yang bisa diunduh di halaman ini.")
		return
	}

	label := "video"
	if kind == kindMP3 {
		label = "audio (mp3)"
	}
	ctx.Send(fmt.Sprintf("📥 Mengunduh %d %s dari halaman %d…", len(videos), label, res.Page))

	sent, failed := 0, 0
	for i, video := range videos {
		if i > 0 {
			time.Sleep(playlistDelay)
		}
		if err := downloadPlaylistItem(ctx, video, kind); err != nil {
			failed++
			ctx.Send(fmt.Sprintf("❌ Video %d (%s) gagal: %v", i+1, video.Title, err))
			continue
		}
		sent++
	}

	summary := fmt.Sprintf("✅ Selesai: %d %s terkirim", sent, label)
	if failed > 0 {
		summary += fmt.Sprintf(", %d gagal", failed)
	}
	ctx.Send(summary)
}

// downloadPlaylistItem fetches one entry as audio or video and sends it.
func downloadPlaylistItem(ctx *hc.Ctx, video api.YtPlaylistVideo, kind playlistKind) error {
	var query api.YtDownloadResult
	if err := api.Default().Get("/yt/query", map[string]string{"url": video.URL}, &query); err != nil {
		return err
	}
	title := query.Title
	if title == "" {
		title = video.Title
	}

	if kind == kindMP3 {
		return sendPlaylistAudio(ctx, &query, title)
	}
	return sendPlaylistVideo(ctx, &query, title)
}

// sendPlaylistVideo downloads the best video format and sends it as a video.
func sendPlaylistVideo(ctx *hc.Ctx, query *api.YtDownloadResult, title string) error {
	chosen, ok := bestVideoFormat(query.VideoFormats)
	if !ok {
		return fmt.Errorf("tidak ada format video")
	}
	data, mime, err := api.Download(chosen.URL)
	if err != nil {
		return err
	}
	helper.SendMedia(ctx, data, mime, title)
	return nil
}

// sendPlaylistAudio downloads the best audio format, converts it to mp3, and
// sends it as a document.
func sendPlaylistAudio(ctx *hc.Ctx, query *api.YtDownloadResult, title string) error {
	chosen, ok := bestAudioFormat(query.AudioFormats)
	if !ok {
		return fmt.Errorf("tidak ada format audio")
	}
	data, mime, err := api.Download(chosen.URL)
	if err != nil {
		return err
	}

	// Audio from googlevideo is fragmented MP4/DASH; convert it to mp3 so the
	// document is a real mp3. Other audio (already mp3) is kept as-is.
	ext := strings.TrimPrefix(chosen.Ext, ".")
	if ext == "" {
		ext = extByMime(mime)
	}
	if ext != "mp3" {
		if mp3, convErr := helper.ConvertToMP3(data); convErr == nil {
			data, ext = mp3, "mp3"
		}
	}

	filename := sanitizeFilename(title)
	if filename == "" {
		filename = "audio"
	}
	filename += "." + ext
	ctx.SendDocument(data, title, filename)
	return nil
}

// bestVideoFormat picks the largest video format that has a URL, which is
// usually the highest quality. Ties and missing sizes fall back to the last
// usable entry, matching how /fb picks its best video.
func bestVideoFormat(formats []api.YtFormat) (api.YtFormat, bool) {
	var best api.YtFormat
	found := false
	for _, f := range formats {
		if f.URL == "" {
			continue
		}
		if !found || f.Filesize >= best.Filesize {
			best = f
			found = true
		}
	}
	return best, found
}

// bestAudioFormat picks the largest audio format that has a URL.
func bestAudioFormat(formats []api.YtFormat) (api.YtFormat, bool) {
	var best api.YtFormat
	found := false
	for _, f := range formats {
		if f.URL == "" {
			continue
		}
		if !found || f.Filesize >= best.Filesize {
			best = f
			found = true
		}
	}
	return best, found
}

// extByMime returns a file extension for a MIME type, defaulting to ".bin".
func extByMime(mime string) string {
	switch {
	case strings.HasPrefix(mime, "audio/mpeg"), strings.HasPrefix(mime, "audio/mp3"):
		return "mp3"
	case strings.HasPrefix(mime, "audio/"):
		return "m4a"
	default:
		return "bin"
	}
}

// sanitizeFilename strips characters that are unsafe in a WhatsApp document
// filename and caps the length.
func sanitizeFilename(name string) string {
	replacer := strings.NewReplacer(
		"/", "_", "\\", "_", ":", "_", "*", "_", "?", "_",
		"\"", "_", "<", "_", ">", "_", "|", "_", "\n", " ", "\r", " ", "\t", " ",
	)
	name = strings.TrimSpace(replacer.Replace(name))
	if len(name) > 100 {
		name = name[:100]
	}
	return name
}
