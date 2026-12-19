package download

import (
	"regexp"

	"neo/api"
	hc "neo/context"
	"neo/core"
	"neo/helper"
)

var igURLRegex = regexp.MustCompile(`(?i)(?:instagram\.com|instagr\.am)\/(?:p|reel|tv|share)\/([a-zA-Z0-9_\-]+)`)

type instagramVideo struct {
	Src       string `json:"src"`
	Thumbnail string `json:"thumbnail"`
}

type instagramResult struct {
	Images []string         `json:"images"`
	Videos []instagramVideo `json:"videos"`
}

func init() { core.Default.Register(Instagram) }

var Instagram = &core.Command{
	Name:        "instagram",
	Aliases:     []string{"ig"},
	Category:    "download",
	Description: "Mengunduh foto atau video Instagram",
	Usage:       "ig <link instagram>",
	Example:     "ig https://www.instagram.com/p/CbBjBXhPYx-/",
	Run: func(ctx *hc.Ctx) {
		url := ctx.Arg(0)
		if url == "" {
			ctx.Usage("Link Instagram belum dikirim.")
			return
		}
		if !igURLRegex.MatchString(url) {
			ctx.Usage("Link Instagram tidak valid: " + url)
			return
		}

		ctx.Send("🔎 Mengambil media...")
		var res instagramResult
		if err := api.Default().Get("/ig", map[string]string{"url": url}, &res); err != nil {
			ctx.Reply("❌ Gagal mengambil media: " + err.Error())
			return
		}

		if len(res.Videos)+len(res.Images) == 0 {
			ctx.Reply("❌ Tidak ada media yang bisa diunduh. Pastikan postingan publik dan bukan story.")
			return
		}

		for _, video := range res.Videos {
			data, mime, err := api.Download(video.Src)
			if err != nil {
				ctx.Reply("❌ Gagal mengunduh video: " + err.Error())
				return
			}
			helper.SendMedia(ctx, data, mime, "")
		}

		for _, imgURL := range res.Images {
			data, mime, err := api.Download(imgURL)
			if err != nil {
				ctx.Reply("❌ Gagal mengunduh foto: " + err.Error())
				return
			}
			helper.SendMedia(ctx, data, mime, "")
		}
	},
}
