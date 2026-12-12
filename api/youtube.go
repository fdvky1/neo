package api

import (
	"sync"
	"time"
)

// YtFormat is one selectable download format from /yt/query or /fb.
type YtFormat struct {
	Ext        string `json:"ext"`
	Filesize   int64  `json:"filesize"`
	FormatID   string `json:"formatId"`
	HasAudio   bool   `json:"hasAudio"`
	Resolution string `json:"resolution"`
	URL        string `json:"url"`
}

type YtDownloadResult struct {
	AudioFormats []YtFormat `json:"audioFormats"`
	Thumbnail    string     `json:"thumbnail"`
	Title        string     `json:"title"`
	VideoFormats []YtFormat `json:"videoFormats"`
	VideoID      string     `json:"videoId"`
}

// Find returns the format with the given ID. Audio formats are only
// considered when no video format matches.
func (r *YtDownloadResult) Find(formatID string) (YtFormat, bool, bool) {
	for _, f := range r.VideoFormats {
		if f.FormatID == formatID && f.URL != "" {
			return f, false, true
		}
	}
	for _, f := range r.AudioFormats {
		if f.FormatID == formatID && f.URL != "" {
			return f, true, true
		}
	}
	return YtFormat{}, false, false
}

// HasFormatID reports whether formatID is downloadable.
func (r *YtDownloadResult) HasFormatID(formatID string) bool {
	_, _, ok := r.Find(formatID)
	return ok
}

const formatSessionTTL = 10 * time.Minute

type formatSession struct {
	result    *YtDownloadResult
	expiresAt time.Time
}

var (
	sessionMu      sync.Mutex
	formatSessions = map[string]formatSession{}
)

func sessionKey(chatID, senderID string) string { return chatID + "|" + senderID }

// SetFormats remembers a picker result for a user, so their next reply with
// a format ID can be resolved without tracking the picker message ID.
func SetFormats(chatID, senderID string, result *YtDownloadResult) {
	sessionMu.Lock()
	defer sessionMu.Unlock()

	now := time.Now()
	for key, s := range formatSessions {
		if now.After(s.expiresAt) {
			delete(formatSessions, key)
		}
	}
	formatSessions[sessionKey(chatID, senderID)] = formatSession{
		result:    result,
		expiresAt: now.Add(formatSessionTTL),
	}
}

func GetFormats(chatID, senderID string) (*YtDownloadResult, bool) {
	sessionMu.Lock()
	defer sessionMu.Unlock()

	key := sessionKey(chatID, senderID)
	s, ok := formatSessions[key]
	if !ok {
		return nil, false
	}
	if time.Now().After(s.expiresAt) {
		delete(formatSessions, key)
		return nil, false
	}
	return s.result, true
}
