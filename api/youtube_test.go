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

	if _, ok := res.Find("18"); !ok {
		t.Error("Find(18) = false, want video format")
	}
	if _, ok := res.Find("140"); !ok {
		t.Error("Find(140) = false, want audio format")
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
	session := &FormatSession{Result: res, MessageID: "m1"}
	SetFormats("chat", "user", session)

	if got, ok := GetFormats("chat", "user"); !ok || got != session {
		t.Fatalf("GetFormats after SetFormats = %v, %v", got, ok)
	}
	if _, ok := GetFormats("chat", "other"); ok {
		t.Error("GetFormats leaked session to another sender")
	}

	formatSessions.mu.Lock()
	formatSessions.entries[sessionKey("chat", "user")] = sessionEntry[*FormatSession]{value: session, expiresAt: time.Now().Add(-time.Second)}
	formatSessions.mu.Unlock()

	if _, ok := GetFormats("chat", "user"); ok {
		t.Error("GetFormats returned an expired session")
	}
}

func TestTakeFormatsOnlyOnce(t *testing.T) {
	session := &FormatSession{Result: &YtDownloadResult{
		Title:        "t",
		VideoFormats: []YtFormat{{FormatID: "18", URL: "u"}},
	}}
	SetFormats("chat", "user", session)

	if _, ok := TakeFormats("chat", "user", "nope"); ok {
		t.Fatal("TakeFormats accepted an unknown format")
	}
	if got, ok := TakeFormats("chat", "user", "18"); !ok || got != session {
		t.Fatalf("TakeFormats = %v, %v", got, ok)
	}
	if _, ok := TakeFormats("chat", "user", "18"); ok {
		t.Error("TakeFormats returned a session twice")
	}
	if _, ok := GetFormats("chat", "user"); ok {
		t.Error("GetFormats returned a consumed session")
	}
}

func TestClearFormatsOnlyMatchingSession(t *testing.T) {
	first := &FormatSession{Result: &YtDownloadResult{Title: "a"}}
	second := &FormatSession{Result: &YtDownloadResult{Title: "b"}}
	SetFormats("chat", "user", first)

	if ClearFormats("chat", "user", second) {
		t.Error("ClearFormats removed a different session")
	}
	if ClearFormats("chat", "user", first) != true {
		t.Error("ClearFormats did not remove the matching session")
	}
	if _, ok := GetFormats("chat", "user"); ok {
		t.Error("session survived ClearFormats")
	}
}

func TestBestFormats(t *testing.T) {
	formats := []YtFormat{
		{FormatID: "140", URL: "a", Filesize: 100},
		{FormatID: "251", URL: "", Filesize: 999}, // no URL, must be skipped
		{FormatID: "139", URL: "c", Filesize: 300},
	}
	res := &YtDownloadResult{AudioFormats: formats, VideoFormats: formats}

	if got, ok := res.BestAudio(); !ok || got.FormatID != "139" {
		t.Fatalf("BestAudio = %+v, %v; want 139", got, ok)
	}
	if got, ok := res.BestVideo(); !ok || got.FormatID != "139" {
		t.Fatalf("BestVideo = %+v, %v; want 139", got, ok)
	}
	if _, ok := (&YtDownloadResult{}).BestAudio(); ok {
		t.Fatal("BestAudio on empty result returned a format")
	}
}

func TestBestAudioM4APrefersLargestM4A(t *testing.T) {
	res := &YtDownloadResult{AudioFormats: []YtFormat{
		{FormatID: "140", Ext: "m4a", URL: "u140", Filesize: 500},
		{FormatID: "139", Ext: "m4a", URL: "u139", Filesize: 300},
		{FormatID: "251", Ext: "webm", URL: "u251", Filesize: 900},
		{FormatID: "141", Ext: ".m4a", URL: "u141", Filesize: 200},
	}}
	got, ok := res.BestAudioM4A()
	if !ok || got.FormatID != "140" {
		t.Fatalf("BestAudioM4A = %+v, %v; want 140 (largest m4a)", got, ok)
	}

	// No m4a available: fall back to the best audio format of any type.
	fallback := &YtDownloadResult{AudioFormats: []YtFormat{
		{FormatID: "251", Ext: "webm", URL: "u251", Filesize: 900},
	}}
	got, ok = fallback.BestAudioM4A()
	if !ok || got.FormatID != "251" {
		t.Fatalf("BestAudioM4A fallback = %+v, %v; want 251", got, ok)
	}

	if _, ok := (&YtDownloadResult{}).BestAudioM4A(); ok {
		t.Fatal("BestAudioM4A on empty result returned a format")
	}
}
