// Package msgcache keeps the last few messages in memory so later events can
// look them up by chat and message ID. WhatsApp's revoke protocol message only
// carries the key of the deleted message, so anti-revoke needs the original
// content remembered when it arrived.
package msgcache

import (
	"sync"
	"time"

	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	waTypes "go.mau.fi/whatsmeow/types"
)

// Entry is one remembered message.
type Entry struct {
	Message   *waE2E.Message
	Sender    waTypes.JID
	PushName  string
	Timestamp time.Time
}

const (
	ttl      = time.Hour
	maxItems = 2000
)

type storedEntry struct {
	Entry
	expiresAt time.Time
}

var (
	mu      sync.Mutex
	entries = map[string]storedEntry{}
	order   []string // insertion order, for bounded eviction
)

func key(chat, id string) string { return chat + "|" + id }

// Put remembers a message. The oldest entries are dropped once the cache is
// full, so a busy group cannot grow it without bound.
func Put(chat, id string, entry Entry) {
	if chat == "" || id == "" || entry.Message == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()

	now := time.Now()
	if _, exists := entries[key(chat, id)]; !exists {
		order = append(order, key(chat, id))
	}
	entries[key(chat, id)] = storedEntry{Entry: entry, expiresAt: now.Add(ttl)}

	// Drop expired entries from the front, then the oldest if still over the cap.
	for len(order) > 0 {
		k := order[0]
		stored, ok := entries[k]
		if ok && now.Before(stored.expiresAt) && len(entries) <= maxItems {
			break
		}
		delete(entries, k)
		order = order[1:]
	}
}

// Get returns a remembered message, or false when it is missing or expired.
func Get(chat, id string) (Entry, bool) {
	mu.Lock()
	defer mu.Unlock()

	k := key(chat, id)
	stored, ok := entries[k]
	if !ok {
		return Entry{}, false
	}
	if time.Now().After(stored.expiresAt) {
		delete(entries, k)
		return Entry{}, false
	}
	return stored.Entry, true
}

// Delete removes one remembered message, so a handled revoke cannot be replayed.
func Delete(chat, id string) {
	mu.Lock()
	defer mu.Unlock()
	delete(entries, key(chat, id))
}
