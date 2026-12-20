package media

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

func TestSplitFlag(t *testing.T) {
	rest, found := splitFlag([]string{"atas", "-s", "bawah"}, "-s")
	if !found || len(rest) != 2 || rest[0] != "atas" || rest[1] != "bawah" {
		t.Fatalf("splitFlag = %v, %v", rest, found)
	}
	if rest, found := splitFlag([]string{"atas"}, "-s"); found || len(rest) != 1 {
		t.Fatalf("splitFlag without flag = %v, %v", rest, found)
	}
}

func TestSplitMemeText(t *testing.T) {
	tests := []struct {
		in, top, bottom string
	}{
		{"atas|bawah", "atas", "bawah"},
		{"hanya atas", "hanya atas", ""},
		{"|bawah", "", "bawah"},
		{"atas|", "atas", ""},
		{"atas|bawah|lebih", "atas", "bawah|lebih"},
	}
	for _, tt := range tests {
		top, bottom := splitMemeText(tt.in)
		if top != tt.top || bottom != tt.bottom {
			t.Errorf("splitMemeText(%q) = (%q, %q), want (%q, %q)", tt.in, top, bottom, tt.top, tt.bottom)
		}
	}
}

func TestRenderMemeKeepsSize(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 400, 300))
	for y := 0; y < 300; y++ {
		for x := 0; x < 400; x++ {
			src.Set(x, y, color.RGBA{R: 40, G: 80, B: 120, A: 255})
		}
	}
	var in bytes.Buffer
	if err := jpeg.Encode(&in, src, nil); err != nil {
		t.Fatal(err)
	}

	out, err := renderMeme(in.Bytes(), "teks atas", "teks bawah")
	if err != nil {
		t.Fatal(err)
	}
	img, format, err := image.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if format != "jpeg" {
		t.Errorf("format = %q, want jpeg", format)
	}
	if b := img.Bounds(); b.Dx() != 400 || b.Dy() != 300 {
		t.Errorf("meme = %dx%d, want 400x300", b.Dx(), b.Dy())
	}
}

func TestRenderMemeRejectsNonImage(t *testing.T) {
	if _, err := renderMeme([]byte("not an image"), "a", "b"); err == nil {
		t.Error("renderMeme accepted non-image input")
	}
}

func TestWrapMemeTextFitsWidth(t *testing.T) {
	// No font needed for the empty case.
	if got := wrapMemeText(nil, "   ", 100); got != nil {
		t.Errorf("wrapMemeText(blank) = %v, want nil", got)
	}
}
