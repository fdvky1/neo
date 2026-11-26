package media

import "testing"

func TestCouldBeAudio(t *testing.T) {
	tests := []struct {
		mimetype, filename string
		want               bool
	}{
		{"audio/mpeg", "song.mp3", true},
		{"audio/mp4", "voice.m4a", true},
		{"video/mp4", "clip.mp4", true},
		{"application/ogg", "sound.oga", true},
		{"application/octet-stream", "renamed.wav", true},
		{"", "noext.opus", true},
		{"application/pdf", "doc.pdf", false},
		{"application/zip", "bundle.zip", false},
		{"application/vnd.openxmlformats-officedocument.wordprocessingml.document", "letter.docx", false},
		{"text/plain", "notes.txt", false},
		{"image/jpeg", "photo.jpg", false},
	}
	for _, tt := range tests {
		if got := couldBeAudio(tt.mimetype, tt.filename); got != tt.want {
			t.Errorf("couldBeAudio(%q, %q) = %v, want %v", tt.mimetype, tt.filename, got, tt.want)
		}
	}
}
