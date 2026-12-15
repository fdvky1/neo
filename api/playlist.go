package api

import (
	"fmt"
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

// PlaylistPage fetches one page of a YouTube playlist.
func (c *Client) PlaylistPage(rawURL string, page int) (*YtPlaylistResult, error) {
	var res YtPlaylistResult
	if err := c.Get("/yt/playlist", map[string]string{
		"url":  rawURL,
		"page": fmt.Sprint(page),
	}, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// --- playlist picker session ---

// PlaylistSession is the picker state for one user: the playlist URL and the
// page they are currently looking at.
type PlaylistSession struct {
	URL          string
	Page         int
	Result       *YtPlaylistResult
	DocumentOnly bool
	MessageID    string
}

var playlistSessions = newSessionStore[PlaylistSession]()

// SetPlaylistSession remembers the playlist a user is browsing.
func SetPlaylistSession(chatID, senderID, url string, page int, result *YtPlaylistResult, documentOnly bool, messageID string) {
	playlistSessions.set(sessionKey(chatID, senderID), PlaylistSession{
		URL:          url,
		Page:         page,
		Result:       result,
		DocumentOnly: documentOnly,
		MessageID:    messageID,
	})
}

// GetPlaylistSession returns the playlist a user is browsing.
func GetPlaylistSession(chatID, senderID string) (PlaylistSession, bool) {
	return playlistSessions.get(sessionKey(chatID, senderID))
}

// ClearPlaylistSession ends the picker for a user.
func ClearPlaylistSession(chatID, senderID string) {
	playlistSessions.clear(sessionKey(chatID, senderID))
}

// ClearPlaylistSessionIf ends the picker only if it is still the message with
// the given ID, so a stale timeout cannot delete a newer page.
func ClearPlaylistSessionIf(chatID, senderID, messageID string) bool {
	playlistSessions.mu.Lock()
	defer playlistSessions.mu.Unlock()
	key := sessionKey(chatID, senderID)
	current, ok := playlistSessions.entries[key]
	if !ok || current.value.MessageID != messageID {
		return false
	}
	delete(playlistSessions.entries, key)
	return true
}
