package helper

import (
	"bytes"
	"os/exec"
	"testing"

	"github.com/davidbyttow/govips/v2/vips"
)

func TestConvertAudioToOgg(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is not installed")
	}

	cmd := exec.Command("ffmpeg", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-f", "wav", "pipe:1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	wav, err := cmd.Output()
	if err != nil {
		t.Fatalf("generate test audio: %v: %s", err, stderr.String())
	}

	ogg, seconds, err := ConvertAudioToOgg(wav)
	if err != nil {
		t.Fatal(err)
	}
	if len(ogg) == 0 || seconds != 1 || !bytes.HasPrefix(ogg, []byte("OggS")) {
		t.Fatalf("unexpected conversion: %d bytes, %d seconds", len(ogg), seconds)
	}
}

func TestConvertImageToWebp(t *testing.T) {
	// Wide image: must be contained and centered into a 512x512 canvas.
	src, err := vips.Black(800, 200)
	if err != nil {
		t.Fatal(err)
	}
	png, _, err := src.ExportPng(nil)
	src.Close()
	if err != nil {
		t.Fatal(err)
	}

	out, err := ConvertImageToWebp(png)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(out, []byte("RIFF")) || !bytes.Contains(out[:16], []byte("WEBP")) {
		t.Fatal("output is not webp")
	}
	if len(out) > 1_000_000 {
		t.Fatalf("sticker too large: %d bytes", len(out))
	}

	check, err := vips.NewImageFromBuffer(out)
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	if check.Width() != 512 || check.Height() != 512 {
		t.Fatalf("want 512x512 canvas, got %dx%d", check.Width(), check.Height())
	}
}
