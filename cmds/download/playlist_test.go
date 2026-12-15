package download

import (
	"testing"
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
