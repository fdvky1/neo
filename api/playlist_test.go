package api

import (
	"testing"
	"time"
)

func TestPlaylistSessionLifecycle(t *testing.T) {
	res := &YtPlaylistResult{Title: "Playlist", Page: 2}
	SetPlaylistSession("chat", "user", "https://youtube.com/playlist?list=x", 2, res, false, "m1")

	got, ok := GetPlaylistSession("chat", "user")
	if !ok || got.Page != 2 || got.Result != res || got.URL == "" {
		t.Fatalf("GetPlaylistSession = %+v, %v", got, ok)
	}

	if _, ok := GetPlaylistSession("chat", "other"); ok {
		t.Error("session leaked to another sender")
	}

	ClearPlaylistSession("chat", "user")
	if _, ok := GetPlaylistSession("chat", "user"); ok {
		t.Error("session survived Clear")
	}
}

func TestPlaylistSessionExpires(t *testing.T) {
	SetPlaylistSession("chat", "user", "u", 1, &YtPlaylistResult{}, false, "m1")
	playlistSessions.mu.Lock()
	s := playlistSessions.entries[sessionKey("chat", "user")]
	s.expiresAt = time.Now().Add(-time.Second)
	playlistSessions.entries[sessionKey("chat", "user")] = s
	playlistSessions.mu.Unlock()

	if _, ok := GetPlaylistSession("chat", "user"); ok {
		t.Error("expired session returned")
	}
}

func TestDownloadableVideosSkipsEmptyURL(t *testing.T) {
	res := &YtPlaylistResult{Videos: []YtPlaylistVideo{
		{Title: "a", URL: "u1"},
		{Title: "b"},
		{Title: "c", URL: "u3"},
	}}
	got := res.DownloadableVideos()
	if len(got) != 2 || got[0].Title != "a" || got[1].Title != "c" {
		t.Fatalf("DownloadableVideos = %+v", got)
	}
}

func TestClearPlaylistSessionIfOnlyMatchingMessage(t *testing.T) {
	SetPlaylistSession("chat", "user", "u", 1, &YtPlaylistResult{}, false, "m1")
	if ClearPlaylistSessionIf("chat", "user", "other") {
		t.Error("ClearPlaylistSessionIf removed a newer page")
	}
	if !ClearPlaylistSessionIf("chat", "user", "m1") {
		t.Error("ClearPlaylistSessionIf did not remove the matching page")
	}
	if _, ok := GetPlaylistSession("chat", "user"); ok {
		t.Error("session survived ClearPlaylistSessionIf")
	}
}
