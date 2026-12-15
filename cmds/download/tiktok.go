package download

import (
	"fmt"
	"regexp"

	"neo/api"
	hc "neo/context"
	"neo/core"
	"neo/helper"
)

var ttURLRegex = regexp.MustCompile(`(?i)^https?://(?:[\w-]+\.)?tiktok\.com(?:/.*)?$`)

type tiktokResult struct {
	Description string   `json:"description"`
	ImageURL    []string `json:"image_url"`
	Username    string   `json:"username"`
	VideoURL    []string `json:"video_url"`
}

func init() { core.Default.Register(TikTok) }

var TikTok = &core.Command{
	Name:        "tiktok",
	Aliases:     []string{"tt", "tk"},
	Category:    "download",
	Description: "Mengunduh video atau foto TikTok tanpa watermark",
	Usage:       "tiktok <link tiktok>",
	Example:     "tiktok https://www.tiktok.com/@username/video/1234567890",
	Run: func(ctx *hc.Ctx) {
		url := ctx.Arg(0)
		if url == "" {
			ctx.Usage("Link TikTok belum dikirim.")
			return
		}
		if !ttURLRegex.MatchString(url) {
			ctx.Usage("Link TikTok tidak valid: " + url)
			return
		}

		ctx.Send("🔎 Mengambil media...")
		var res tiktokResult
		if err := api.Default().Get("/tiktok", map[string]string{"url": url}, &res); err != nil {
			ctx.Reply("❌ Gagal mengambil media: " + err.Error())
			return
		}

		caption := "@" + res.Username
		if res.Description != "" {
			caption += "\n" + res.Description
		}

		switch {
		case len(res.VideoURL) > 0:
			data, mime, err := api.Download(res.VideoURL[0])
			if err != nil {
				ctx.Reply("❌ Gagal mengunduh video: " + err.Error())
				return
			}
			helper.SendMedia(ctx, data, mime, caption)
		case len(res.ImageURL) > 0:
			for i, imgURL := range res.ImageURL {
				data, mime, err := api.Download(imgURL)
				if err != nil {
					ctx.Reply(fmt.Sprintf("❌ Gagal mengunduh foto %d: %v", i+1, err))
					return
				}
				helper.SendMedia(ctx, data, mime, caption)
			}
		default:
			ctx.Reply("❌ Tidak ada media yang bisa diunduh untuk link ini.")
		}
	},
}
