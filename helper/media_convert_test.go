package helper

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"github.com/davidbyttow/govips/v2/vips"
)

func TestConvertToMP3(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}

	cmd := exec.Command("ffmpeg", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-f", "wav", "pipe:1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	wav, err := cmd.Output()
	if err != nil {
		t.Fatalf("generate test audio: %v: %s", err, stderr.String())
	}

	mp3, err := ConvertToMP3(wav)
	if err != nil {
		t.Fatal(err)
	}
	if len(mp3) == 0 || (!bytes.HasPrefix(mp3, []byte("ID3")) && !bytes.HasPrefix(mp3, []byte{0xff, 0xfb})) {
		t.Fatalf("unexpected mp3 output: %d bytes, prefix % x", len(mp3), mp3[:min(4, len(mp3))])
	}
}

func TestConvertToMP3FailsForImage(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	if _, err := ConvertToMP3([]byte("not media")); err == nil {
		t.Fatal("ConvertToMP3 accepted non-media input")
	}
}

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

func TestConvertAudioToOggClipsTo15s(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is not installed")
	}

	cmd := exec.Command("ffmpeg", "-f", "lavfi", "-i", "sine=frequency=440:duration=20", "-f", "wav", "pipe:1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	wav, err := cmd.Output()
	if err != nil {
		t.Fatalf("generate test audio: %v: %s", err, stderr.String())
	}

	_, seconds, err := ConvertAudioToOgg(wav)
	if err != nil {
		t.Fatal(err)
	}
	if seconds != 15 {
		t.Fatalf("want audio clipped to 15s, got %ds", seconds)
	}
}

// hasFFmpegEncoder reports whether the installed ffmpeg was built with the
// named encoder. Homebrew's default build omits libwebp, so the video sticker
// test can only run where the encoder exists.
func hasFFmpegEncoder(name string) bool {
	out, err := exec.Command("ffmpeg", "-hide_banner", "-encoders").Output()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[1] == name {
			return true
		}
	}
	return false
}

func TestConvertVideoToWebpFitsStickerLimit(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	if !hasFFmpegEncoder("libwebp") {
		t.Skip("ffmpeg was built without libwebp")
	}

	// A 20s clip at the default quality is over 1 MB, so this only passes by
	// stepping the quality ladder down.
	cmd := exec.Command("ffmpeg", "-f", "lavfi", "-i", "testsrc2=size=512x512:rate=25:duration=20",
		"-c:v", "libx264", "-preset", "ultrafast", "-f", "matroska", "pipe:1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	vid, err := cmd.Output()
	if err != nil {
		t.Fatalf("generate test video: %v: %s", err, stderr.String())
	}

	out, err := ConvertVideoToWebp(vid)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > MaxStickerSize {
		t.Fatalf("sticker too large: %d bytes", len(out))
	}
	if !bytes.HasPrefix(out, []byte("RIFF")) || !bytes.Contains(out[:16], []byte("WEBP")) {
		t.Fatal("output is not webp")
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

func TestConvertToProfileJpeg(t *testing.T) {
	// Wide image: must be centre-cropped and scaled up to a 640x640 JPEG.
	src, err := vips.Black(1200, 600)
	if err != nil {
		t.Fatal(err)
	}
	png, _, err := src.ExportPng(nil)
	src.Close()
	if err != nil {
		t.Fatal(err)
	}

	out, err := ConvertToProfileJpeg(png)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(out, []byte{0xff, 0xd8, 0xff}) {
		t.Fatalf("output is not jpeg: % x", out[:4])
	}

	check, err := vips.NewImageFromBuffer(out)
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	if check.Width() != 640 || check.Height() != 640 {
		t.Fatalf("want 640x640, got %dx%d", check.Width(), check.Height())
	}
}
