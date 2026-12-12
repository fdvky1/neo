package api

import (
	"sync"
	"time"
)

// YtPlaylistVideo is one entry of a YouTube playlist page.
type YtPlaylistVideo struct {
	Author       string `json:"author"`
	Duration     int    `json:"duration"`
	DurationText string `json:"durationText"`
	Index        int    `json:"index"`
	Thumbnail    string `json:"thumbnail"`
	Title        string `json:"title"`
	URL          string `json:"url"`
	VideoID      string `json:"videoId"`
	Views        int64  `json:"views"`
}

// YtPlaylistResult is one page of /yt/playlist.
type YtPlaylistResult struct {
	Author      string            `json:"author"`
	HasNextPage bool              `json:"hasNextPage"`
	HasPrevPage bool              `json:"hasPrevPage"`
	Page        int               `json:"page"`
	PageSize    int               `json:"pageSize"`
	PlaylistID  string            `json:"playlistId"`
	Thumbnail   string            `json:"thumbnail"`
	Title       string            `json:"title"`
	TotalPages  int               `json:"totalPages"`
	TotalVideos int               `json:"totalVideos"`
	Videos      []YtPlaylistVideo `json:"videos"`
}

// DownloadableVideos returns the page's videos that have a URL.
func (r *YtPlaylistResult) DownloadableVideos() []YtPlaylistVideo {
	out := make([]YtPlaylistVideo, 0, len(r.Videos))
	for _, v := range r.Videos {
		if v.URL != "" {
			out = append(out, v)
		}
	}
	return out
}

const playlistSessionTTL = 10 * time.Minute

// PlaylistSession is the picker state for one user: the playlist URL and the
// page they are currently looking at.
type PlaylistSession struct {
	URL       string
	Page      int
	Result    *YtPlaylistResult
	expiresAt time.Time
}

var (
	playlistMu       sync.Mutex
	playlistSessions = map[string]PlaylistSession{}
)

// SetPlaylistSession remembers the playlist a user is browsing.
func SetPlaylistSession(chatID, senderID, url string, page int, result *YtPlaylistResult) {
	playlistMu.Lock()
	defer playlistMu.Unlock()

	now := time.Now()
	for key, s := range playlistSessions {
		if now.After(s.expiresAt) {
			delete(playlistSessions, key)
		}
	}
	playlistSessions[sessionKey(chatID, senderID)] = PlaylistSession{
		URL:       url,
		Page:      page,
		Result:    result,
		expiresAt: now.Add(playlistSessionTTL),
	}
}

// GetPlaylistSession returns the playlist a user is browsing.
func GetPlaylistSession(chatID, senderID string) (PlaylistSession, bool) {
	playlistMu.Lock()
	defer playlistMu.Unlock()

	key := sessionKey(chatID, senderID)
	s, ok := playlistSessions[key]
	if !ok {
		return PlaylistSession{}, false
	}
	if time.Now().After(s.expiresAt) {
		delete(playlistSessions, key)
		return PlaylistSession{}, false
	}
	return s, true
}

// ClearPlaylistSession ends the picker for a user.
func ClearPlaylistSession(chatID, senderID string) {
	playlistMu.Lock()
	defer playlistMu.Unlock()
	delete(playlistSessions, sessionKey(chatID, senderID))
}
