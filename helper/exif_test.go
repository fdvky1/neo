package helper

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"testing"
)

func TestInjectSoundExif(t *testing.T) {
	vp8 := []byte{0x9d, 0x01, 0x2a, 0x00, 0x00, 0x00, 0x00, 0x02, 0x00, 0x02} // 512x512 frame header
	var webp bytes.Buffer
	webp.WriteString("RIFF\x00\x00\x00\x00WEBPVP8 ")
	binary.Write(&webp, binary.LittleEndian, uint32(len(vp8)))
	webp.Write(vp8)
	binary.LittleEndian.PutUint32(webp.Bytes()[4:8], uint32(webp.Len()-8))

	audio := []byte("opus-data")

	out, err := InjectSoundExif(webp.Bytes(), "Pack", "Author", audio)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(audio)
	want := []byte(`"sound-sha256":"` + base64.StdEncoding.EncodeToString(hash[:]) + `"`)
	if !bytes.Contains(out, want) {
		t.Fatalf("missing sound-sha256 in EXIF: %q", want)
	}
}
