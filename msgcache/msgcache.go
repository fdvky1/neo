// Package msgcache remembers incoming messages so anti-revoke can resend one
// after it is deleted. WhatsApp's revoke protocol message only carries the
// key of the deleted message, so the original content has to be kept when it
// arrives.
//
// Storage is whatsmeow's session SQLite store through its EventBuffer
// interface (the whatsmeow_retry_buffer table). Entries are JSON-encoded with
// the message proto as a base64 field, so the format is self-describing and
// survives restarts. Only keys and expiry times are held in RAM; expired rows
// are overwritten with a tombstone so their content does not linger.
package msgcache

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"time"

	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	waTypes "go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// Entry is one remembered message.
type Entry struct {
	Message   *waE2E.Message
	Sender    waTypes.JID
	PushName  string
	Timestamp time.Time
}

// Buffer is the subset of whatsmeow's store.EventBuffer used here. Keeping it
// narrow makes the storage layer easy to fake in tests.
type Buffer interface {
	GetOutgoingEvent(ctx context.Context, chatJID, altChatJID waTypes.JID, id waTypes.MessageID) (string, []byte, error)
	AddOutgoingEvent(ctx context.Context, chatJID waTypes.JID, id waTypes.MessageID, format string, plaintext []byte) error
	DeleteOldOutgoingEvents(ctx context.Context) error
}

const (
	ttl           = time.Hour
	format        = "antirevoke"
	deletedFormat = "antirevoke-deleted"
	cleanupPeriod = 12 * time.Hour
	sweepPeriod   = time.Minute
)

var (
	// mu guards the in-memory index (where entries live and when they expire,
	// never their content) and the sweep/cleanup timers.
	mu          sync.Mutex
	index       = map[string]pending{}
	lastSweep   time.Time
	lastCleanup time.Time
)

type pending struct {
	chat      waTypes.JID
	id        string
	expiresAt time.Time
}

type storedEntry struct {
	Sender    string `json:"sender"`
	PushName  string `json:"pushName"`
	Timestamp int64  `json:"timestamp"` // original message time, unix ms
	StoredAt  int64  `json:"storedAt"`  // cache insert time, unix ms
	Message   []byte `json:"message"`   // proto-marshaled waE2E.Message
}

func indexKey(chat waTypes.JID, id string) string { return chat.String() + "|" + id }

// Put remembers a message in the session store. Missing or deleted devices
// are ignored rather than failing the message pipeline.
func Put(buf Buffer, chat waTypes.JID, id string, entry Entry) {
	if buf == nil || chat.IsEmpty() || id == "" || entry.Message == nil {
		return
	}
	now := time.Now()
	blob, err := encode(entry, now)
	if err != nil {
		return
	}
	if err := buf.AddOutgoingEvent(context.Background(), chat, id, format, blob); err != nil {
		log.Printf("msgcache: store %s in %s: %v", id, chat, err)
		return
	}
	var expired []pending
	mu.Lock()
	index[indexKey(chat, id)] = pending{chat: chat, id: id, expiresAt: now.Add(ttl)}
	if now.Sub(lastSweep) >= sweepPeriod {
		lastSweep = now
		for k, p := range index {
			if now.After(p.expiresAt) {
				expired = append(expired, p)
				delete(index, k)
			}
		}
	}
	mu.Unlock()

	for _, p := range expired {
		if err := buf.AddOutgoingEvent(context.Background(), p.chat, p.id, deletedFormat, []byte{0}); err != nil {
			log.Printf("msgcache: expire %s in %s: %v", p.id, p.chat, err)
		}
	}
	maybeCleanup(buf)
}

// Get returns a remembered message, or false when it is missing or expired.
func Get(buf Buffer, chat waTypes.JID, id string) (Entry, bool) {
	if buf == nil || chat.IsEmpty() || id == "" {
		return Entry{}, false
	}
	f, blob, err := buf.GetOutgoingEvent(context.Background(), chat, waTypes.EmptyJID, id)
	if err != nil || f != format || len(blob) == 0 {
		return Entry{}, false
	}
	entry, ok := decode(blob, time.Now())
	if !ok {
		Delete(buf, chat, id)
		return Entry{}, false
	}
	return entry, true
}

// Delete tombstones one remembered message, so a handled revoke cannot be
// replayed and its content is no longer readable.
func Delete(buf Buffer, chat waTypes.JID, id string) {
	if buf == nil || chat.IsEmpty() || id == "" {
		return
	}
	mu.Lock()
	delete(index, indexKey(chat, id))
	mu.Unlock()
	if err := buf.AddOutgoingEvent(context.Background(), chat, id, deletedFormat, []byte{0}); err != nil {
		log.Printf("msgcache: delete %s in %s: %v", id, chat, err)
	}
}

func encode(entry Entry, now time.Time) ([]byte, error) {
	msg, err := proto.Marshal(entry.Message)
	if err != nil {
		return nil, err
	}
	return json.Marshal(storedEntry{
		Sender:    entry.Sender.String(),
		PushName:  entry.PushName,
		Timestamp: entry.Timestamp.UnixMilli(),
		StoredAt:  now.UnixMilli(),
		Message:   msg,
	})
}

func decode(blob []byte, now time.Time) (Entry, bool) {
	var stored storedEntry
	if err := json.Unmarshal(blob, &stored); err != nil {
		return Entry{}, false
	}
	if now.Sub(time.UnixMilli(stored.StoredAt)) > ttl {
		return Entry{}, false
	}
	msg := &waE2E.Message{}
	if err := proto.Unmarshal(stored.Message, msg); err != nil {
		return Entry{}, false
	}
	sender, _ := waTypes.ParseJID(stored.Sender)
	return Entry{
		Message:   msg,
		Sender:    sender,
		PushName:  stored.PushName,
		Timestamp: time.UnixMilli(stored.Timestamp),
	}, true
}

// maybeCleanup drops rows older than whatsmeow's retry-store horizon at most
// once per cleanupPeriod, so the table stays bounded across restarts too.
func maybeCleanup(buf Buffer) {
	mu.Lock()
	if !lastCleanup.IsZero() && time.Since(lastCleanup) < cleanupPeriod {
		mu.Unlock()
		return
	}
	lastCleanup = time.Now()
	mu.Unlock()
	if err := buf.DeleteOldOutgoingEvents(context.Background()); err != nil {
		log.Printf("msgcache: cleanup: %v", err)
	}
}

// resetForTest clears the in-memory expiry index and timers.
func resetForTest() {
	mu.Lock()
	index = map[string]pending{}
	lastSweep = time.Time{}
	lastCleanup = time.Time{}
	mu.Unlock()
}
