package download

import (
	"strings"

	hc "neo/context"
	"neo/core"
)

func init() {
	core.Default.Register(Download)
	core.Default.Use(docFlagMiddleware)
}

// docFlagMiddleware strips --doc/-d from every download command's arguments
// and sets DocumentOnly on the context.
func docFlagMiddleware(ctx *hc.Ctx) bool {
	if cmd := core.Default.Get(ctx.Cmd()); cmd != nil && cmd.Category == "download" {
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
	Description: "Mengunduh link YouTube, Facebook, TikTok, atau Instagram secara otomatis",
	Usage:       "download <link>",
	Example:     "dl https://youtu.be/dQw4w9WgXcQ",
	Guide: "Alias *mp3* mengunduh audio (YouTube memakai ytmp3, media lain " +
		"dikonversi ke mp3 bila bisa), *mp4* mengunduh video terbaik.\n" +
		"Tambahkan *--doc* atau *-d* untuk mengirim hasilnya sebagai dokumen.",
	Run: func(ctx *hc.Ctx) {
		url := ctx.Arg(0)
		if url == "" {
			ctx.Usage("Link belum dikirim.")
			return
		}

		cmd := ctx.Cmd()
		source := detectDownloadSource(url)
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
		default:
			ctx.Usage("Link tidak dikenali: " + url)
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
