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

		// /fb reports no filesize; the last entry is the best quality one.
		best, ok := lastWithURL(res.VideoFormats)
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

// lastWithURL returns the last format that has a download URL.
func lastWithURL(formats []api.YtFormat) (api.YtFormat, bool) {
	for i := len(formats) - 1; i >= 0; i-- {
		if formats[i].URL != "" {
			return formats[i], true
		}
	}
	return api.YtFormat{}, false
}
