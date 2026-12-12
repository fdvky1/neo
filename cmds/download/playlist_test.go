package download

import (
	"testing"

	"neo/api"
)

func TestIsPlaylistURL(t *testing.T) {
	tests := []struct {
		url  string
		want bool
	}{
		{"https://www.youtube.com/playlist?list=PLabc123", true},
		{"https://youtube.com/watch?v=dQw4w9WgXcQ&list=PLabc123", false},
		{"https://youtu.be/dQw4w9WgXcQ", false},
		{"https://youtu.be/dQw4w9WgXcQ?list=PLabc123", false},
		{"https://www.youtube.com/watch?v=dQw4w9WgXcQ", false},
		{"https://example.com/playlist?list=PLabc123", false},
	}
	for _, tt := range tests {
		if got := isPlaylistURL(tt.url); got != tt.want {
			t.Errorf("isPlaylistURL(%q) = %v, want %v", tt.url, got, tt.want)
		}
	}
}

func TestBestAudioFormat(t *testing.T) {
	formats := []api.YtFormat{
		{FormatID: "140", URL: "a", Filesize: 100},
		{FormatID: "251", URL: "", Filesize: 999}, // no URL, must be skipped
		{FormatID: "139", URL: "c", Filesize: 300},
	}
	got, ok := bestAudioFormat(formats)
	if !ok || got.FormatID != "139" {
		t.Fatalf("bestAudioFormat = %+v, %v; want 139", got, ok)
	}

	if _, ok := bestAudioFormat(nil); ok {
		t.Fatal("bestAudioFormat(nil) returned a format")
	}
}

func TestSanitizeFilename(t *testing.T) {
	tests := map[string]string{
		"Lagu Bagus":   "Lagu Bagus",
		"a/b:c*d?e":    "a_b_c_d_e",
		`he said "hi"`: "he said _hi_",
		"line\nbreak":  "line break",
		"":             "",
	}
	for in, want := range tests {
		if got := sanitizeFilename(in); got != want {
			t.Errorf("sanitizeFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExtByMime(t *testing.T) {
	tests := map[string]string{
		"audio/mpeg": "mp3",
		"audio/mp4":  "m4a",
		"audio/ogg":  "m4a",
		"video/mp4":  "bin",
	}
	for mime, want := range tests {
		if got := extByMime(mime); got != want {
			t.Errorf("extByMime(%q) = %q, want %q", mime, got, want)
		}
	}
}
