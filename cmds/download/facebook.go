package download

import (
	"regexp"

	"neo/api"
	hc "neo/context"
	"neo/core"
	"neo/helper"
)

var fbURLRegex = regexp.MustCompile(`(?i)(?:facebook\.com|fb\.com|fb\.watch)\/(?:share\/[pr]\/|reel\/|watch\/?\?v=|.*\/videos\/)?([a-zA-Z0-9_\-]+)`)

func init() { core.Default.Register(Facebook) }

var Facebook = &core.Command{
	Name:        "facebook",
	Aliases:     []string{"fb"},
	Category:    "download",
	Description: "Mengunduh video atau audio Facebook",
	Usage:       "fb <link facebook>",
	Example:     "fb https://www.facebook.com/reel/10153231379946729",
	Run: func(ctx *hc.Ctx) {
		url := ctx.Arg(0)
		if url == "" {
			ctx.Usage("Link Facebook belum dikirim.")
			return
		}
		if !fbURLRegex.MatchString(url) {
			ctx.Usage("Link Facebook tidak valid: " + url)
			return
		}

		ctx.Send("🔎 Mengambil video...")
		var res api.YtDownloadResult
		if err := api.Default().Get("/fb", map[string]string{"url": url}, &res); err != nil {
			ctx.Reply("❌ Gagal mengambil data video: " + err.Error())
			return
		}

		best, ok := bestFacebookFormat(res.VideoFormats)
		if !ok {
			ctx.Reply("❌ Video tidak ditemukan. Pastikan postingan bisa diakses publik.")
			return
		}

		data, mime, err := api.Download(best.URL)
		if err != nil {
			ctx.Reply("❌ Gagal mengunduh video: " + err.Error())
			return
		}
		helper.SendMedia(ctx, data, mime, res.Title)
	},
}

// bestFacebookFormat picks the format to download from /fb. The API orders
// progressive formats worst→best (sd, hd), so the last one with a URL is the
// highest quality. It prefers a format that also carries audio, so the result
// is never a silent video, and only falls back to a silent/video-only entry
// when nothing with audio is available.
func bestFacebookFormat(formats []api.YtFormat) (api.YtFormat, bool) {
	var best api.YtFormat
	foundAudio := false
	for _, f := range formats {
		if f.URL == "" || !f.HasAudio {
			continue
		}
		best, foundAudio = f, true // later entries are higher quality
	}
	if foundAudio {
		return best, true
	}
	return lastWithURL(formats)
}

// lastWithURL returns the last format that has a download URL.
func lastWithURL(formats []api.YtFormat) (api.YtFormat, bool) {
	for i := len(formats) - 1; i >= 0; i-- {
		if formats[i].URL != "" {
			return formats[i], true
		}
	}
	return api.YtFormat{}, false
}
