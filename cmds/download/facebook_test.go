package download

import (
	"testing"

	"neo/api"
)

func TestLastWithURL(t *testing.T) {
	formats := []api.YtFormat{{URL: "sd"}, {URL: "hd"}, {URL: ""}}
	if got, ok := lastWithURL(formats); !ok || got.URL != "hd" {
		t.Fatalf("lastWithURL = %+v, %v; want hd", got, ok)
	}

	if _, ok := lastWithURL([]api.YtFormat{{URL: ""}}); ok {
		t.Fatal("lastWithURL accepted a format without URL")
	}
	if _, ok := lastWithURL(nil); ok {
		t.Fatal("lastWithURL accepted an empty list")
	}
}

func TestBestFacebookFormatPrefersAudio(t *testing.T) {
	// sd then hd, both with audio: the later (hd) wins.
	formats := []api.YtFormat{
		{FormatID: "sd", URL: "sd", HasAudio: true},
		{FormatID: "hd", URL: "hd", HasAudio: true},
	}
	got, ok := bestFacebookFormat(formats)
	if !ok || got.FormatID != "hd" {
		t.Fatalf("bestFacebookFormat = %+v, %v; want hd", got, ok)
	}

	// A higher-quality entry without audio must not beat one with audio.
	mixed := []api.YtFormat{
		{FormatID: "sd", URL: "sd", HasAudio: true},
		{FormatID: "hd", URL: "hd", HasAudio: false},
	}
	got, ok = bestFacebookFormat(mixed)
	if !ok || got.FormatID != "sd" {
		t.Fatalf("bestFacebookFormat = %+v, %v; want sd (only entry with audio)", got, ok)
	}

	// Nothing claims audio: fall back to the last entry with a URL.
	silent := []api.YtFormat{
		{FormatID: "sd", URL: "sd"},
		{FormatID: "hd", URL: "hd"},
	}
	got, ok = bestFacebookFormat(silent)
	if !ok || got.FormatID != "hd" {
		t.Fatalf("bestFacebookFormat = %+v, %v; want hd fallback", got, ok)
	}

	if _, ok := bestFacebookFormat(nil); ok {
		t.Fatal("bestFacebookFormat(nil) returned a format")
	}
}
