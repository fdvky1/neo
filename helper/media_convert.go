package helper

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"

	"github.com/davidbyttow/govips/v2/vips"
)

func ConvertImageToWebp(imgData []byte) ([]byte, error) {
	// Shrink on load: libvips decodes JPEG at reduced scale instead of full resolution.
	img, err := vips.NewThumbnailWithSizeFromBuffer(imgData, 512, 512, vips.InterestingNone, vips.SizeBoth)
	if err != nil {
		return nil, fmt.Errorf("failed to load/resize image: %w", err)
	}
	defer img.Close()

	// Center in 512x512 canvas with transparent background (fit: contain)
	w, h := img.Width(), img.Height()
	if w != 512 || h != 512 {
		// Grayscale loads as b-w; a 4-value background needs RGB bands.
		if img.Interpretation() != vips.InterpretationSRGB {
			if err := img.ToColorSpace(vips.InterpretationSRGB); err != nil {
				return nil, fmt.Errorf("failed to convert colorspace: %w", err)
			}
		}
		if !img.HasAlpha() {
			if err := img.AddAlpha(); err != nil {
				return nil, fmt.Errorf("failed to add alpha: %w", err)
			}
		}
		left := (512 - w) / 2
		top := (512 - h) / 2
		if err := img.EmbedBackgroundRGBA(left, top, 512, 512, &vips.ColorRGBA{R: 0, G: 0, B: 0, A: 0}); err != nil {
			return nil, fmt.Errorf("failed to embed: %w", err)
		}
	}

	webpBuf, _, err := img.ExportWebp(&vips.WebpExportParams{
		Quality:         85,
		Lossless:        false,
		ReductionEffort: 2,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to export webp: %w", err)
	}

	return webpBuf, nil
}

func ConvertAudioToOgg(audioData []byte) ([]byte, uint32, error) {
	ffmpegCmd := exec.Command("ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-i", "pipe:0", "-vn", "-ac", "1", "-ar", "48000",
		"-t", "15",
		"-c:a", "libopus", "-b:a", "32k", "-f", "ogg", "pipe:1",
	)
	ffmpegCmd.Stdin = bytes.NewReader(audioData)
	var outBuf bytes.Buffer
	var stderr bytes.Buffer
	ffmpegCmd.Stdout = &outBuf
	ffmpegCmd.Stderr = &stderr
	if err := ffmpegCmd.Run(); err != nil {
		return nil, 0, fmt.Errorf("ffmpeg audio convert failed: %w, stderr: %s", err, stderr.String())
	}

	tmp, err := os.CreateTemp("", "audio-sticker-*.ogg")
	if err != nil {
		return nil, 0, fmt.Errorf("create audio probe file: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(outBuf.Bytes()); err != nil {
		tmp.Close()
		return nil, 0, fmt.Errorf("write audio probe file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, 0, fmt.Errorf("close audio probe file: %w", err)
	}

	probe := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1", tmp.Name())
	var duration bytes.Buffer
	probe.Stdout = &duration
	if err := probe.Run(); err != nil {
		return nil, 0, fmt.Errorf("ffprobe audio duration failed: %w", err)
	}
	var seconds float64
	if _, err := fmt.Sscanf(duration.String(), "%f", &seconds); err != nil || seconds <= 0 {
		return nil, 0, fmt.Errorf("invalid audio duration %q", duration.String())
	}
	return outBuf.Bytes(), uint32(seconds + 0.5), nil
}

// MaxStickerSize is the WhatsApp sticker limit that freezes oversized stickers.
const MaxStickerSize = 1_000_000

func ConvertVideoToWebp(vidData []byte) ([]byte, error) {
	// Step quality down until the sticker fits; a fixed quality still overflows on
	// noisy video (measured: 15s of noise is 2.3 MB even at quality 0).
	for _, q := range []int{65, 30, 20, 10, 0} {
		out, err := convertVideoToWebp(vidData, q)
		if err != nil {
			return nil, err
		}
		if len(out) <= MaxStickerSize {
			return out, nil
		}
	}
	return nil, fmt.Errorf("video is too detailed for a sticker under 1 MB")
}

func convertVideoToWebp(vidData []byte, quality int) ([]byte, error) {
	ffmpegCmd := exec.Command("ffmpeg",
		"-y", "-hide_banner", "-loglevel", "error",
		"-threads", "0",
		"-i", "pipe:0",
		"-ss", "00:00:00", "-t", "00:00:15",
		"-vcodec", "libwebp",
		"-vf", "fps=10,scale=512:512:flags=bicubic:force_original_aspect_ratio=increase,crop=512:512,setsar=1",
		"-compression_level", "2",
		"-q:v", fmt.Sprint(quality),
		"-loop", "0",
		"-an",
		"-f", "webp", "pipe:1",
	)

	ffmpegCmd.Stdin = bytes.NewReader(vidData)
	var outBuf bytes.Buffer
	var stderr bytes.Buffer
	ffmpegCmd.Stdout = &outBuf
	ffmpegCmd.Stderr = &stderr

	if err := ffmpegCmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg direct convert failed: %w, stderr: %s", err, stderr.String())
	}

	return outBuf.Bytes(), nil
}
