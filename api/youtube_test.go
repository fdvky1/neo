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
	if _, ok := res.Find("140"); ok {
		t.Error("Find(140) = true, want audio formats excluded from code selection")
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

	if got, ok := res.BestVideo(); !ok || got.FormatID != "139" {
		t.Fatalf("BestVideo = %+v, %v; want 139", got, ok)
	}
}

func TestBestPlayableAudioPicksLargestPlayable(t *testing.T) {
	res := &YtDownloadResult{AudioFormats: []YtFormat{
		{FormatID: "251", Ext: "webm", URL: "u251", Filesize: 900},
		{FormatID: "123", Ext: "mp3", URL: "u123", Filesize: 100},
		{FormatID: "140", Ext: "m4a", URL: "u140", Filesize: 200},
	}}
	got, ok := res.BestPlayableAudio()
	if !ok || got.FormatID != "140" {
		t.Fatalf("BestPlayableAudio = %+v, %v; want 140 (largest playable)", got, ok)
	}

	mp3Only := &YtDownloadResult{AudioFormats: []YtFormat{
		{FormatID: "251", Ext: "webm", URL: "u251", Filesize: 900},
		{FormatID: "123", Ext: "mp3", URL: "u123", Filesize: 100},
	}}
	got, ok = mp3Only.BestPlayableAudio()
	if !ok || got.FormatID != "123" {
		t.Fatalf("BestPlayableAudio = %+v, %v; want 123 (mp3)", got, ok)
	}

	webmOnly := &YtDownloadResult{AudioFormats: []YtFormat{
		{FormatID: "251", Ext: "webm", URL: "u251", Filesize: 900},
	}}
	if _, ok := webmOnly.BestPlayableAudio(); ok {
		t.Fatal("BestPlayableAudio accepted a webm format")
	}
}

func TestTakeFormatsAudio(t *testing.T) {
	session := &FormatSession{Result: &YtDownloadResult{
		Title:        "t",
		AudioFormats: []YtFormat{{FormatID: "140", Ext: "m4a", URL: "u"}},
	}}
	SetFormats("chat", "user", session)

	if got, ok := TakeFormatsAudio("chat", "user"); !ok || got != session {
		t.Fatalf("TakeFormatsAudio = %v, %v", got, ok)
	}
	if _, ok := TakeFormatsAudio("chat", "user"); ok {
		t.Error("TakeFormatsAudio returned a session twice")
	}

	// A picker with no playable audio stays open for a format code reply.
	webm := &FormatSession{Result: &YtDownloadResult{
		Title:        "t",
		AudioFormats: []YtFormat{{FormatID: "251", Ext: "webm", URL: "u"}},
	}}
	SetFormats("chat2", "user", webm)
	if _, ok := TakeFormatsAudio("chat2", "user"); ok {
		t.Fatal("TakeFormatsAudio consumed a session without playable audio")
	}
	if _, ok := GetFormats("chat2", "user"); !ok {
		t.Error("TakeFormatsAudio closed a session it could not serve")
	}
}
