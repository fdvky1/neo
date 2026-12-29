package download

import (
	"regexp"
	"strings"

	hc "neo/context"
	"neo/core"
)

var linkInTextRegex = regexp.MustCompile(`(?i)https?://[^\s]+`)

func init() {
	core.Default.Register(Download)
	core.Default.Use(docFlagMiddleware)
	core.Default.Use(quotedLinkMiddleware)
}

// quotedLinkMiddleware fills an empty download argument from the link in the
// replied-to message, so "/dl" or "/fb" can be used as a reply.
func quotedLinkMiddleware(ctx *hc.Ctx) bool {
	if cmd := core.Default.Get(ctx.Cmd()); cmd == nil || cmd.Category != "download" || cmd == YouTubeSearch || len(ctx.Arguments()) > 0 {
		return false
	}
	if link := findLink(hc.Text(hc.GetQuotedMessage(ctx.Message()))); link != "" {
		ctx.SetArguments([]string{link})
	}
	return false
}

// isDownloadCommand reports whether the message invoked any download-category
// command (including the unified /download and its aliases).
func isDownloadCommand(ctx *hc.Ctx) bool {
	cmd := core.Default.Get(ctx.Cmd())
	return cmd != nil && cmd.Category == "download"
}

// linkArg returns the first argument when it is a link re accepts; otherwise
// it replies with the command's usage and reports false.
func linkArg(ctx *hc.Ctx, re *regexp.Regexp, site string) (string, bool) {
	url := ctx.Arg(0)
	switch {
	case url == "":
		ctx.Usage("Link " + site + " belum dikirim.")
	case !re.MatchString(url):
		ctx.Usage("Link " + site + " tidak valid: " + url)
	default:
		return url, true
	}
	return "", false
}

// findLink returns the first http(s) URL in text, or "".
func findLink(text string) string {
	return linkInTextRegex.FindString(text)
}

// docFlagMiddleware strips --doc/-d from every download command's arguments
// and sets DocumentOnly on the context.
func docFlagMiddleware(ctx *hc.Ctx) bool {
	if isDownloadCommand(ctx) {
		ctx.SetArguments(parseDocFlag(ctx))
	}
	return false
}

// Download detects the link type and forwards to the matching downloader.
// The mp3 alias converts the result to audio when possible; mp4 forces the
// best video on YouTube.
var Download = &core.Command{
	Name:        "download",
	Aliases:     []string{"dl", "unduh", "mp3", "mp4"},
	Category:    "download",
	Description: "Mengunduh video atau audio dari YouTube, Facebook, TikTok, dan Instagram",
	Usage:       "download <link>",
	Example:     "dl https://youtu.be/dQw4w9WgXcQ",
	Guide: "Alias *mp3* mengunduh audio (YouTube memakai ytmp3, media lain " +
		"dikonversi ke mp3 bila bisa), *mp4* mengunduh video terbaik.\n" +
		"Kirim kata kunci (bukan link) untuk mencari di YouTube, atau balas " +
		"pesan berisi link dengan perintah ini untuk mengunduhnya.\n" +
		"Tambahkan *--doc* atau *-d* untuk mengirim hasilnya sebagai dokumen.",
	Run: func(ctx *hc.Ctx) {
		url := ctx.Arg(0)
		if url == "" {
			ctx.Usage("Link belum dikirim.")
			return
		}

		cmd := ctx.Cmd()
		source := detectDownloadSource(url)
		if source == "" {
			if !strings.Contains(ctx.ArgsFrom(0), "://") {
				runYouTubeSearch(ctx)
				return
			}
			ctx.Usage("Link tidak dikenali: " + url)
			return
		}
		if source == "youtube" {
			mode := ytModePicker
			switch cmd {
			case "mp3":
				mode = ytModeAudio
			case "mp4":
				mode = ytModeVideo
			}
			runYouTube(ctx, url, mode)
			return
		}

		// Non-YouTube media is downloaded as-is, then converted to mp3 when
		// the mp3 alias was used.
		ctx.SetAudioOnly(cmd == "mp3")
		switch source {
		case "facebook":
			Facebook.Run(ctx)
		case "tiktok":
			TikTok.Run(ctx)
		case "instagram":
			Instagram.Run(ctx)
		}
	},
}

// parseDocFlag removes --doc/-d from the arguments, sets DocumentOnly on the
// context when present, and returns the remaining arguments.
func parseDocFlag(ctx *hc.Ctx) []string {
	var rest []string
	doc := false
	for _, arg := range ctx.Arguments() {
		switch strings.ToLower(arg) {
		case "--doc", "--document", "-d":
			doc = true
		default:
			rest = append(rest, arg)
		}
	}
	ctx.SetDocumentOnly(ctx.DocumentOnly() || doc)
	return rest
}

// detectDownloadSource returns the downloader that handles url, or "".
func detectDownloadSource(url string) string {
	switch {
	case isPlaylistURL(url) || ytURLRegex.MatchString(url):
		return "youtube"
	case fbURLRegex.MatchString(url):
		return "facebook"
	case ttURLRegex.MatchString(url):
		return "tiktok"
	case igURLRegex.MatchString(url):
		return "instagram"
	default:
		return ""
	}
}
