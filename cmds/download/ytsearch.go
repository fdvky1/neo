package download

import (
	"fmt"
	"strconv"
	"strings"

	"neo/api"
	hc "neo/context"
	"neo/core"
)

func init() {
	core.Default.Register(YouTubeSearch)
	core.Default.Use(ytSearchMiddleware)
}

// YouTubeSearch searches YouTube and lists the results so the user can pick
// one by replying with its number.
var YouTubeSearch = &core.Command{
	Name:        "ytsearch",
	Aliases:     []string{"yts", "youtubesearch"},
	Category:    "download",
	Description: "Mencari video YouTube lalu mengunduhnya",
	Usage:       "ytsearch <kata kunci>",
	Example:     "ytsearch lofi hip hop",
	Hidden:      true,
	Guide: "Bot menampilkan daftar hasil pencarian. Balas nomor hasil untuk " +
		"membuka pilihan format unduhan, atau *cancel* untuk berhenti.\n" +
		"Tambahkan *--doc* atau *-d* untuk mengirim hasilnya sebagai dokumen.",
	Run: runYouTubeSearch,
}

func runYouTubeSearch(ctx *hc.Ctx) {
	query := strings.TrimSpace(ctx.ArgsFrom(0))
	if query == "" {
		ctx.Usage("Kata kunci pencarian belum dikirim.")
		return
	}

	msgID, _ := ctx.EditTextOrResend("", "🔎 Mencari di YouTube...")
	results, err := api.Default().YTSearch(query)
	if err != nil {
		ctx.EditTextOrResend(msgID, "❌ Gagal mencari: "+err.Error())
		return
	}
	results = searchableResults(results)
	if len(results) == 0 {
		ctx.EditTextOrResend(msgID, "❌ Tidak ada hasil untuk *"+query+"*.")
		return
	}

	id, _ := ctx.EditTextOrResend(msgID, searchCaption(query, results))
	chat, sender := ctx.SessionIDs()
	api.SetSearchSession(chat, sender, results, ctx.DocumentOnly(), id)
	ctx.RevokeAfter(id, api.SessionTTL, func() bool {
		return api.ExpireSearchSession(chat, sender, id)
	})
}

// searchableResults keeps only results whose URL is a valid YouTube link.
func searchableResults(results []api.YtSearchResult) []api.YtSearchResult {
	out := make([]api.YtSearchResult, 0, len(results))
	for _, r := range results {
		if ytURLRegex.MatchString(r.URL) {
			out = append(out, r)
		}
	}
	return out
}

// searchCaption renders the numbered search results and reply instructions.
func searchCaption(query string, results []api.YtSearchResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "🔎 *Hasil pencarian: %s*\n\n", query)
	for i, r := range results {
		title := r.Title
		if title == "" {
			title = "Tanpa judul"
		}
		fmt.Fprintf(&b, "%d. %s\n", i+1, title)
		var meta []string
		if r.Author != "" {
			meta = append(meta, "👤 "+r.Author)
		}
		if r.Views != "" {
			meta = append(meta, "👁 "+r.Views)
		}
		if r.Ago != "" {
			meta = append(meta, "🕒 "+r.Ago)
		}
		if len(meta) > 0 {
			fmt.Fprintf(&b, "   %s\n", strings.Join(meta, " · "))
		}
	}
	b.WriteString("\nBalas nomor untuk memilih video, *cancel* untuk berhenti.")
	return b.String()
}

// ytSearchMiddleware handles number/cancel replies while a search result list
// is open. The session is per sender, so bare replies from someone who never
// searched are left alone, and commands are never intercepted.
func ytSearchMiddleware(ctx *hc.Ctx) bool {
	if ctx.Cmd() != "" {
		return false
	}
	chat, sender := ctx.SessionIDs()
	session, ok := api.GetSearchSession(chat, sender)
	if !ok {
		return false
	}
	if session.DocumentOnly {
		ctx.SetDocumentOnly(true)
	}

	action := strings.ToLower(strings.TrimSpace(hc.ParseMessageText(ctx.Event())))
	switch action {
	case "cancel", "batal", "no", "tidak":
		api.ClearSearchSession(chat, sender)
		if session.MessageID != "" {
			ctx.RevokeMessage(session.MessageID)
		}
		ctx.Reply("❌ Pencarian dibatalkan.")
		return true
	}

	idx, ok := parseSearchChoice(action, len(session.Results))
	if !ok {
		return false
	}
	api.ClearSearchSession(chat, sender)
	if session.MessageID != "" {
		ctx.RevokeMessage(session.MessageID)
	}
	runYouTube(ctx, session.Results[idx].URL, ytModePicker)
	return true
}

// parseSearchChoice turns a 1-based reply number into a 0-based result index.
func parseSearchChoice(text string, total int) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil || n < 1 || n > total {
		return 0, false
	}
	return n - 1, true
}
