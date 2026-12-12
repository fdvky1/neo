package media

import (
	"testing"

	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
)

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

func TestSAModeFor(t *testing.T) {
	video := &waE2E.Message{VideoMessage: &waE2E.VideoMessage{}}
	image := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{}}
	sticker := &waE2E.Message{StickerMessage: &waE2E.StickerMessage{}}
	text := &waE2E.Message{Conversation: strptr("halo")}

	tests := []struct {
		name        string
		msg, quoted *waE2E.Message
		want        saMode
	}{
		{"video attached", video, nil, saAudio},
		{"video quoted", text, video, saAudio},
		{"image attached", image, nil, saSticker},
		{"image quoted", text, image, saSticker},
		{"sticker quoted", text, sticker, saSticker},
		{"text only", text, nil, saQuote},
		{"video wins over image", video, image, saAudio},
	}
	for _, tt := range tests {
		if got := saModeFor(tt.msg, tt.quoted); got != tt.want {
			t.Errorf("%s: saModeFor = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func strptr(s string) *string { return &s }
