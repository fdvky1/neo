package api

import (
	"strings"
	"sync"
	"time"

	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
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

// Find returns the downloadable format with the given ID. Video formats win
// over audio formats when both share an ID.
func (r *YtDownloadResult) Find(formatID string) (YtFormat, bool) {
	for _, f := range r.VideoFormats {
		if f.FormatID == formatID && f.URL != "" {
			return f, true
		}
	}
	for _, f := range r.AudioFormats {
		if f.FormatID == formatID && f.URL != "" {
			return f, true
		}
	}
	return YtFormat{}, false
}

// HasFormatID reports whether formatID is downloadable.
func (r *YtDownloadResult) HasFormatID(formatID string) bool {
	_, ok := r.Find(formatID)
	return ok
}

// BestVideo returns the largest video format that has a URL, which is
// usually the highest quality.
func (r *YtDownloadResult) BestVideo() (YtFormat, bool) {
	return bestFormat(r.VideoFormats)
}

// BestAudio returns the largest audio format that has a URL.
func (r *YtDownloadResult) BestAudio() (YtFormat, bool) {
	return bestFormat(r.AudioFormats)
}

// BestAudioM4A returns the largest audio format with the given extension
// (e.g. "m4a"), falling back to BestAudio when none match. YouTube offers
// several m4a streams (e.g. 140/139), so picking the largest keeps quality.
func (r *YtDownloadResult) BestAudioM4A() (YtFormat, bool) {
	var m4a []YtFormat
	for _, f := range r.AudioFormats {
		if f.URL != "" && strings.EqualFold(strings.TrimPrefix(f.Ext, "."), "m4a") {
			m4a = append(m4a, f)
		}
	}
	if best, ok := bestFormat(m4a); ok {
		return best, true
	}
	return r.BestAudio()
}

// bestFormat picks the largest format with a URL. Ties and missing sizes
// fall back to the last usable entry.
func bestFormat(formats []YtFormat) (YtFormat, bool) {
	var best YtFormat
	found := false
	for _, f := range formats {
		if f.URL == "" {
			continue
		}
		if !found || f.Filesize >= best.Filesize {
			best = f
			found = true
		}
	}
	return best, found
}

// YTQuery fetches the downloadable formats for a single YouTube video.
func (c *Client) YTQuery(rawURL string) (*YtDownloadResult, error) {
	var res YtDownloadResult
	if err := c.Get("/yt/query", map[string]string{"url": rawURL}, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// --- per-sender picker sessions (format picker and playlist picker) ---

// SessionTTL is how long a picker session stays answerable.
const SessionTTL = 10 * time.Minute

func sessionKey(chatID, senderID string) string { return chatID + "|" + senderID }

// sessionStore is a tiny TTL map keyed by chat+sender, shared by the format
// and playlist pickers so session expiry lives in one place.
type sessionStore[T any] struct {
	mu      sync.Mutex
	entries map[string]sessionEntry[T]
}

type sessionEntry[T any] struct {
	value     T
	expiresAt time.Time
}

func newSessionStore[T any]() *sessionStore[T] {
	return &sessionStore[T]{entries: map[string]sessionEntry[T]{}}
}

func (s *sessionStore[T]) set(key string, value T) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	for k, e := range s.entries {
		if now.After(e.expiresAt) {
			delete(s.entries, k)
		}
	}
	s.entries[key] = sessionEntry[T]{value: value, expiresAt: now.Add(SessionTTL)}
}

func (s *sessionStore[T]) get(key string) (T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	e, ok := s.entries[key]
	if !ok {
		return *new(T), false
	}
	if time.Now().After(e.expiresAt) {
		delete(s.entries, key)
		return *new(T), false
	}
	return e.value, true
}

func (s *sessionStore[T]) clear(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, key)
}

// takeWhere removes and returns an entry when match accepts it, so only the
// first matching reply can use it and a non-matching reply leaves it intact.
func (s *sessionStore[T]) takeWhere(key string, match func(T) bool) (T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	e, ok := s.entries[key]
	if !ok {
		return *new(T), false
	}
	if time.Now().After(e.expiresAt) {
		delete(s.entries, key)
		return *new(T), false
	}
	if !match(e.value) {
		return *new(T), false
	}
	delete(s.entries, key)
	return e.value, true
}

// --- format picker session ---

// FormatSession is the pending format picker: the video's formats plus the
// picker message so the reply can edit it to show download progress.
type FormatSession struct {
	Result       *YtDownloadResult
	MessageID    string
	Message      *waE2E.Message
	DocumentOnly bool
}

var formatSessions = newSessionStore[*FormatSession]()

// SetFormats remembers a picker result for a user, so their next reply with
// a format ID can be resolved without tracking the picker message ID.
func SetFormats(chatID, senderID string, session *FormatSession) {
	formatSessions.set(sessionKey(chatID, senderID), session)
}

func GetFormats(chatID, senderID string) (*FormatSession, bool) {
	return formatSessions.get(sessionKey(chatID, senderID))
}

// TakeFormats consumes the picker session when formatID is downloadable, so
// only the first valid reply wins and a typo does not close the picker.
func TakeFormats(chatID, senderID, formatID string) (*FormatSession, bool) {
	return formatSessions.takeWhere(sessionKey(chatID, senderID), func(s *FormatSession) bool {
		return s.Result.HasFormatID(formatID)
	})
}

// ClearFormats removes the picker session if it is still the one given.
func ClearFormats(chatID, senderID string, session *FormatSession) bool {
	formatSessions.mu.Lock()
	defer formatSessions.mu.Unlock()
	key := sessionKey(chatID, senderID)
	current, ok := formatSessions.entries[key]
	if !ok || current.value != session {
		return false
	}
	delete(formatSessions.entries, key)
	return true
}
