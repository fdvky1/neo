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

// Find returns the downloadable video format with the given ID. Audio is
// picked by reply ("audio"/"mp3"), never by a format code.
func (r *YtDownloadResult) Find(formatID string) (YtFormat, bool) {
	for _, f := range r.VideoFormats {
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
	return bestFormat(r.VideoFormats, nil)
}

// BestPlayableAudio returns the largest audio format WhatsApp plays as-is
// (m4a or mp3). WebM/Opus is excluded because it needs a conversion pass.
func (r *YtDownloadResult) BestPlayableAudio() (YtFormat, bool) {
	return bestFormat(r.AudioFormats, func(f YtFormat) bool {
		switch strings.ToLower(strings.TrimPrefix(f.Ext, ".")) {
		case "m4a", "mp3":
			return true
		}
		return false
	})
}

// bestFormat picks the largest format with a URL that passes keep (when set).
// Ties and missing sizes fall back to the last usable entry.
func bestFormat(formats []YtFormat, keep func(YtFormat) bool) (YtFormat, bool) {
	var best YtFormat
	found := false
	for _, f := range formats {
		if f.URL == "" || (keep != nil && !keep(f)) {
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

// sessionKey names the per-chat, per-sender slot a picker session lives in.
func sessionKey(chatID, senderID string) string { return chatID + "|" + senderID }

// The helpers below key a sessionStore by chat+sender so picker code does not
// repeat the key and match closures.
func setSession[T any](s *sessionStore[T], chatID, senderID string, v T) {
	s.set(sessionKey(chatID, senderID), v)
}

func getSession[T any](s *sessionStore[T], chatID, senderID string) (T, bool) {
	return s.get(sessionKey(chatID, senderID))
}

func clearSession[T any](s *sessionStore[T], chatID, senderID string) {
	s.deleteWhere(sessionKey(chatID, senderID), func(T) bool { return true })
}

func expireSession[T any](s *sessionStore[T], chatID, senderID, messageID string, messageIDOf func(T) string) bool {
	return s.expireWhere(sessionKey(chatID, senderID), func(v T) bool {
		return messageIDOf(v) == messageID
	})
}

// sessionStore is a tiny TTL map keyed by chat+sender, shared by the format
// and playlist pickers so session expiry lives in one place.
type sessionStore[T any] struct {
	mu        sync.Mutex
	entries   map[string]sessionEntry[T]
	lastSweep time.Time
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
	if now.Sub(s.lastSweep) >= time.Minute {
		s.lastSweep = now
		for k, e := range s.entries {
			if now.After(e.expiresAt) {
				delete(s.entries, k)
			}
		}
	}
	s.entries[key] = sessionEntry[T]{value: value, expiresAt: now.Add(SessionTTL)}
}

// lookupLocked returns a live entry, dropping it if expired. Callers hold s.mu.
func (s *sessionStore[T]) lookupLocked(key string) (sessionEntry[T], bool) {
	e, ok := s.entries[key]
	if !ok {
		return sessionEntry[T]{}, false
	}
	if time.Now().After(e.expiresAt) {
		delete(s.entries, key)
		return sessionEntry[T]{}, false
	}
	return e, true
}

func (s *sessionStore[T]) get(key string) (T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	e, ok := s.lookupLocked(key)
	if !ok {
		return *new(T), false
	}
	return e.value, true
}

// deleteWhere removes an entry when match accepts it, reporting whether it
// was there. Used for timers that must not clobber a newer session.
func (s *sessionStore[T]) deleteWhere(key string, match func(T) bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[key]
	if !ok || !match(e.value) {
		return false
	}
	delete(s.entries, key)
	return true
}

// expireWhere removes an entry only if its TTL passed and match accepts it,
// so a stale timeout cannot clear a session that was just renewed.
func (s *sessionStore[T]) expireWhere(key string, match func(T) bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[key]
	if !ok || time.Now().Before(e.expiresAt) || !match(e.value) {
		return false
	}
	delete(s.entries, key)
	return true
}

// takeWhere removes and returns an entry when match accepts it, so only the
// first matching reply can use it and a non-matching reply leaves it intact.
func (s *sessionStore[T]) takeWhere(key string, match func(T) bool) (T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	e, ok := s.lookupLocked(key)
	if !ok || !match(e.value) {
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
	setSession(formatSessions, chatID, senderID, session)
}

func GetFormats(chatID, senderID string) (*FormatSession, bool) {
	return getSession(formatSessions, chatID, senderID)
}

// TakeFormats consumes the picker session when formatID is downloadable, so
// only the first valid reply wins and a typo does not close the picker.
func TakeFormats(chatID, senderID, formatID string) (*FormatSession, bool) {
	return formatSessions.takeWhere(sessionKey(chatID, senderID), func(s *FormatSession) bool {
		return s.Result.HasFormatID(formatID)
	})
}

// TakeFormatsAudio consumes the picker session when it has a playable audio
// format, for the bare "audio"/"mp3" reply.
func TakeFormatsAudio(chatID, senderID string) (*FormatSession, bool) {
	return formatSessions.takeWhere(sessionKey(chatID, senderID), func(s *FormatSession) bool {
		_, ok := s.Result.BestPlayableAudio()
		return ok
	})
}

// ClearFormats removes the picker session if it is still the one given.
func ClearFormats(chatID, senderID string, session *FormatSession) bool {
	return formatSessions.deleteWhere(sessionKey(chatID, senderID), func(s *FormatSession) bool {
		return s == session
	})
}
