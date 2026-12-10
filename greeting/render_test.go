package greeting

import (
	"bytes"
	"image"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/image/font"
)

// fontWidth measures a string with face, in pixels.
func fontWidth(face font.Face, s string) int {
	return font.MeasureString(face, s).Round()
}

// sampleAvatar returns the embedded placeholder as bytes, standing in for a
// real WhatsApp profile picture.
func sampleAvatar(t *testing.T) []byte {
	t.Helper()
	data, err := assets.ReadFile("assets/avatar.png")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestRenderProducesJPEG(t *testing.T) {
	if err := loadAssets(); err != nil {
		t.Fatal(err)
	}

	for _, kind := range []string{KindWelcome, KindLeave} {
		out, err := Render(RenderOptions{
			Kind:        kind,
			UserName:    "628123456789",
			GroupName:   "Grup Belajar Go",
			MemberCount: 42,
			Avatar:      sampleAvatar(t),
			GroupIcon:   sampleAvatar(t),
		})
		if err != nil {
			t.Fatalf("Render(%s) = %v", kind, err)
		}

		img, format, err := image.Decode(bytes.NewReader(out))
		if err != nil {
			t.Fatalf("decode %s card: %v", kind, err)
		}
		if format != "jpeg" {
			t.Errorf("format = %q, want jpeg", format)
		}
		if b := img.Bounds(); b.Dx() != CanvasWidth || b.Dy() != CanvasHeight {
			t.Errorf("%s card = %dx%d, want %dx%d", kind, b.Dx(), b.Dy(), CanvasWidth, CanvasHeight)
		}

		// Keep the render around for manual inspection with -v.
		if testing.Verbose() {
			path := filepath.Join(t.TempDir(), kind+".jpg")
			if err := os.WriteFile(path, out, 0o644); err != nil {
				t.Fatal(err)
			}
			t.Logf("%s card: %s", kind, path)
		}
	}
}

// A greeting must still render when WhatsApp gives us no picture or a broken
// one: the placeholder keeps the card usable.
func TestRenderFallsBackWithoutAvatars(t *testing.T) {
	if err := loadAssets(); err != nil {
		t.Fatal(err)
	}
	out, err := Render(RenderOptions{
		Kind:        KindWelcome,
		UserName:    "628123456789",
		GroupName:   "Grup",
		MemberCount: 1,
		Avatar:      []byte("not an image"),
	})
	if err != nil {
		t.Fatalf("Render = %v", err)
	}
	if len(out) == 0 {
		t.Fatal("empty card")
	}
}

func TestExpandPlaceholders(t *testing.T) {
	got := expand("Halo @%number%, selamat datang di *%subject%* (%user%)", "6281", "Grup", KindWelcome)
	want := "Halo @6281, selamat datang di *Grup* (6281)"
	if got != want {
		t.Errorf("expand = %q, want %q", got, want)
	}

	if got := expand("", "6281", "Grup", KindLeave); got != "Selamat jalan @6281 👋" {
		t.Errorf("empty leave text = %q, want the default with the number filled", got)
	}
}

func TestTruncateToWidth(t *testing.T) {
	if err := loadAssets(); err != nil {
		t.Fatal(err)
	}
	face := faces[36]
	long := "Grup Diskusi Programmer Indonesia Sejahtera Selamanya"
	got := truncateToWidth(face, long, 330)
	if fontWidth(face, got) > 330 {
		t.Errorf("truncated text is %d px wide, want <= 330", fontWidth(face, got))
	}
	if got == long {
		t.Errorf("long text was not truncated: %q", got)
	}
}

// Two greetings can be in flight at once; rendering must be race-free.
func TestRenderConcurrent(t *testing.T) {
	avatar := sampleAvatar(t)
	done := make(chan error, 4)
	for i := 0; i < 4; i++ {
		go func() {
			_, err := Render(RenderOptions{
				Kind: KindWelcome, UserName: "6281", GroupName: "Grup",
				MemberCount: 3, Avatar: avatar, GroupIcon: avatar,
			})
			done <- err
		}()
	}
	for i := 0; i < 4; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}
