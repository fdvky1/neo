package download

import (
	"testing"

	"go.mau.fi/whatsmeow/types/events"
	hc "neo/context"
)

func TestParseDocFlag(t *testing.T) {
	for _, flag := range []string{"--doc", "-d", "--document"} {
		ctx := hc.NewCtx(nil, &events.Message{}, ".", "dl", []string{"https://youtu.be/x", flag})
		rest := parseDocFlag(ctx)
		if !ctx.DocumentOnly() {
			t.Errorf("%s did not set DocumentOnly", flag)
		}
		if len(rest) != 1 || rest[0] != "https://youtu.be/x" {
			t.Errorf("%s left args %v, want only the URL", flag, rest)
		}
	}

	ctx := hc.NewCtx(nil, &events.Message{}, ".", "dl", []string{"https://youtu.be/x"})
	parseDocFlag(ctx)
	if ctx.DocumentOnly() {
		t.Error("DocumentOnly set without a flag")
	}
}

func TestFindLink(t *testing.T) {
	tests := map[string]string{
		"cek ini https://youtu.be/dQw4w9WgXcQ ya": "https://youtu.be/dQw4w9WgXcQ",
		"https://www.tiktok.com/@a/video/1":       "https://www.tiktok.com/@a/video/1",
		"tanpa link":                              "",
	}
	for text, want := range tests {
		if got := findLink(text); got != want {
			t.Errorf("findLink(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestDetectDownloadSource(t *testing.T) {
	tests := map[string]string{
		"https://youtu.be/dQw4w9WgXcQ":                                          "youtube",
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ":                           "youtube",
		"https://www.youtube.com/playlist?list=PLabc":                           "youtube",
		"https://www.facebook.com/reel/123456":                                  "facebook",
		"https://fb.watch/abc":                                                  "facebook",
		"https://www.tiktok.com/@user/video/123":                                "tiktok",
		"https://www.instagram.com/p/abc123/":                                   "instagram",
		"https://www.instagram.com/reel/DhDV6-LodPe/?gwpx=MWNmOWd4ODVtYnJucA==": "instagram",
		"https://www.instagram.com/share/Icjs7Dh1u":                             "instagram",
		"https://example.com/video.mp4":                                         "",
	}
	for url, want := range tests {
		if got := detectDownloadSource(url); got != want {
			t.Errorf("detectDownloadSource(%q) = %q, want %q", url, got, want)
		}
	}
}
