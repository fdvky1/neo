package msgcache

import (
	"context"
	"errors"
	"testing"
	"time"

	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	waTypes "go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

type fakeBuffer struct {
	rows map[string]struct {
		format string
		blob   []byte
	}
	cleaned int
}

func newFakeBuffer() *fakeBuffer {
	return &fakeBuffer{rows: map[string]struct {
		format string
		blob   []byte
	}{}}
}

func (f *fakeBuffer) key(chat waTypes.JID, id string) string { return chat.String() + "|" + id }

func (f *fakeBuffer) GetOutgoingEvent(_ context.Context, chat, _ waTypes.JID, id waTypes.MessageID) (string, []byte, error) {
	row, ok := f.rows[f.key(chat, id)]
	if !ok {
		return "", nil, errors.New("no rows")
	}
	return row.format, row.blob, nil
}

func (f *fakeBuffer) AddOutgoingEvent(_ context.Context, chat waTypes.JID, id waTypes.MessageID, format string, plaintext []byte) error {
	f.rows[f.key(chat, id)] = struct {
		format string
		blob   []byte
	}{format, plaintext}
	return nil
}

func (f *fakeBuffer) DeleteOldOutgoingEvents(context.Context) error {
	f.cleaned++
	return nil
}

func TestPutGetDelete(t *testing.T) {
	resetForTest()
	buf := newFakeBuffer()
	chat := waTypes.NewJID("1203630", waTypes.GroupServer)
	msg := &waE2E.Message{Conversation: proto.String("hello")}
	Put(buf, chat, "MSG1", Entry{Message: msg, Sender: waTypes.NewJID("628", waTypes.DefaultUserServer), PushName: "Budi", Timestamp: time.Now()})

	got, ok := Get(buf, chat, "MSG1")
	if !ok || got.PushName != "Budi" || got.Message.GetConversation() != "hello" || got.Sender.User != "628" {
		t.Fatalf("Get = %+v, %v", got, ok)
	}
	if _, ok := Get(buf, waTypes.NewJID("other", waTypes.GroupServer), "MSG1"); ok {
		t.Error("message leaked to another chat")
	}

	Delete(buf, chat, "MSG1")
	if _, ok := Get(buf, chat, "MSG1"); ok {
		t.Error("Get after Delete = true")
	}
}

func TestExpiredEntryIsDropped(t *testing.T) {
	resetForTest()
	buf := newFakeBuffer()
	chat := waTypes.NewJID("chat", waTypes.DefaultUserServer)
	blob, err := encode(Entry{Message: &waE2E.Message{Conversation: proto.String("x")}, Timestamp: time.Now()}, time.Now().Add(-2*ttl))
	if err != nil {
		t.Fatal(err)
	}
	buf.rows[buf.key(chat, "OLD")] = struct {
		format string
		blob   []byte
	}{format, blob}

	if _, ok := Get(buf, chat, "OLD"); ok {
		t.Error("expired entry returned")
	}
	if buf.rows[buf.key(chat, "OLD")].format != deletedFormat {
		t.Error("expired entry was not tombstoned")
	}
}

func TestExpiredEntriesSweptOnPut(t *testing.T) {
	resetForTest()
	buf := newFakeBuffer()
	chat := waTypes.NewJID("chat", waTypes.DefaultUserServer)
	Put(buf, chat, "OLD", Entry{Message: &waE2E.Message{Conversation: proto.String("old")}})

	mu.Lock()
	p := index[indexKey(chat, "OLD")]
	p.expiresAt = time.Now().Add(-time.Minute)
	index[indexKey(chat, "OLD")] = p
	lastSweep = time.Now().Add(-2 * sweepPeriod)
	mu.Unlock()

	Put(buf, chat, "NEW", Entry{Message: &waE2E.Message{Conversation: proto.String("new")}})
	if buf.rows[buf.key(chat, "OLD")].format != deletedFormat {
		t.Error("sweep did not tombstone the expired row")
	}
	if buf.rows[buf.key(chat, "NEW")].format != format {
		t.Error("sweep touched a live row")
	}
}

func TestPutIgnoresIncompleteEntries(t *testing.T) {
	resetForTest()
	buf := newFakeBuffer()
	Put(buf, waTypes.EmptyJID, "id", Entry{Message: &waE2E.Message{}})
	Put(buf, waTypes.NewJID("c", waTypes.DefaultUserServer), "", Entry{Message: &waE2E.Message{}})
	Put(buf, waTypes.NewJID("c", waTypes.DefaultUserServer), "id", Entry{})
	Put(nil, waTypes.NewJID("c", waTypes.DefaultUserServer), "id", Entry{Message: &waE2E.Message{}})
	if len(buf.rows) != 0 {
		t.Errorf("store has %d entries, want 0", len(buf.rows))
	}
}

func TestCleanupRunsOncePerPeriod(t *testing.T) {
	resetForTest()
	buf := newFakeBuffer()
	Put(buf, waTypes.NewJID("c", waTypes.DefaultUserServer), "1", Entry{Message: &waE2E.Message{Conversation: proto.String("a")}})
	Put(buf, waTypes.NewJID("c", waTypes.DefaultUserServer), "2", Entry{Message: &waE2E.Message{Conversation: proto.String("b")}})
	if buf.cleaned != 1 {
		t.Fatalf("cleanup ran %d times, want 1", buf.cleaned)
	}
}
