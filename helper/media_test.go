package helper

import (
	"testing"
)

func TestSanitizeFilename(t *testing.T) {
	tests := map[string]string{
		"Lagu Bagus":   "Lagu Bagus",
		"a/b:c*d?e":    "a_b_c_d_e",
		`he said "hi"`: "he said _hi_",
		"line\nbreak":  "line break",
		"":             "",
	}
	for in, want := range tests {
		if got := SanitizeFilename(in); got != want {
			t.Errorf("SanitizeFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExtByMIME(t *testing.T) {
	tests := map[string]string{
		"audio/mpeg": ".mp3",
		"audio/mp4":  ".m4a",
		"audio/ogg":  ".m4a",
		"video/mp4":  ".mp4",
	}
	for mime, want := range tests {
		if got := ExtByMIME(mime); got != want {
			t.Errorf("ExtByMIME(%q) = %q, want %q", mime, got, want)
		}
	}
}
