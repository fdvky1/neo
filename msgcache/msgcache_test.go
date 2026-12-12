package msgcache

import (
	"testing"
	"time"

	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestPutGetDelete(t *testing.T) {
	chat, id := "1203630@g.us", "MSG1"
	msg := &waE2E.Message{Conversation: proto.String("hello")}
	Put(chat, id, Entry{Message: msg, PushName: "Budi"})

	got, ok := Get(chat, id)
	if !ok || got.PushName != "Budi" || got.Message.GetConversation() != "hello" {
		t.Fatalf("Get = %+v, %v", got, ok)
	}

	// A different chat must not see the message.
	if _, ok := Get("other@g.us", id); ok {
		t.Error("message leaked to another chat")
	}

	Delete(chat, id)
	if _, ok := Get(chat, id); ok {
		t.Error("Get after Delete = true")
	}
}

func TestExpiredEntryIsDropped(t *testing.T) {
	chat, id := "chat@s.whatsapp.net", "OLD"
	Put(chat, id, Entry{Message: &waE2E.Message{Conversation: proto.String("x")}})

	mu.Lock()
	stored := entries[key(chat, id)]
	stored.expiresAt = time.Now().Add(-time.Second)
	entries[key(chat, id)] = stored
	mu.Unlock()

	if _, ok := Get(chat, id); ok {
		t.Error("expired entry returned")
	}
}

func TestPutIgnoresIncompleteEntries(t *testing.T) {
	Put("", "id", Entry{Message: &waE2E.Message{}})
	Put("chat", "", Entry{Message: &waE2E.Message{}})
	Put("chat", "id", Entry{})
	if len(entries) != 0 {
		t.Errorf("cache has %d entries, want 0", len(entries))
	}
}
