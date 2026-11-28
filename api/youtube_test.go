package api

import (
	"testing"
	"time"
)

func TestYtDownloadResultFind(t *testing.T) {
	res := &YtDownloadResult{
		VideoFormats: []YtFormat{{FormatID: "18", URL: "v"}, {FormatID: "22"}},
		AudioFormats: []YtFormat{{FormatID: "140", URL: "a"}},
	}

	if _, isAudio, ok := res.Find("18"); !ok || isAudio {
		t.Errorf("Find(18) = ok %v, audio %v; want video", ok, isAudio)
	}
	if _, isAudio, ok := res.Find("140"); !ok || !isAudio {
		t.Errorf("Find(140) = ok %v, audio %v; want audio", ok, isAudio)
	}
	// Format 22 exists but has no URL, so it is not downloadable.
	if res.HasFormatID("22") {
		t.Error("HasFormatID(22) = true, want false for empty URL")
	}
	if res.HasFormatID("nope") {
		t.Error("HasFormatID(nope) = true, want false")
	}
}

func TestFormatSession(t *testing.T) {
	res := &YtDownloadResult{Title: "t"}
	SetFormats("chat", "user", res)

	if got, ok := GetFormats("chat", "user"); !ok || got != res {
		t.Fatalf("GetFormats after SetFormats = %v, %v", got, ok)
	}
	if _, ok := GetFormats("chat", "other"); ok {
		t.Error("GetFormats leaked session to another sender")
	}

	sessionMu.Lock()
	formatSessions[sessionKey("chat", "user")] = formatSession{result: res, expiresAt: time.Now().Add(-time.Second)}
	sessionMu.Unlock()

	if _, ok := GetFormats("chat", "user"); ok {
		t.Error("GetFormats returned an expired session")
	}
}
