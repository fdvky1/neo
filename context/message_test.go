package context

import (
	"testing"

	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// Text must read through every wrapper WhatsApp can put around a message.
func TestTextUnwrapsWrappers(t *testing.T) {
	inner := &waE2E.Message{Conversation: proto.String("halo")}

	tests := map[string]*waE2E.Message{
		"plain":            inner,
		"ephemeral":        {EphemeralMessage: &waE2E.FutureProofMessage{Message: inner}},
		"view once":        {ViewOnceMessage: &waE2E.FutureProofMessage{Message: inner}},
		"view once v2":     {ViewOnceMessageV2: &waE2E.FutureProofMessage{Message: inner}},
		"view once v2 ext": {ViewOnceMessageV2Extension: &waE2E.FutureProofMessage{Message: inner}},
		"nested": {EphemeralMessage: &waE2E.FutureProofMessage{
			Message: &waE2E.Message{ViewOnceMessageV2: &waE2E.FutureProofMessage{Message: inner}},
		}},
	}
	for name, msg := range tests {
		if got := Text(msg); got != "halo" {
			t.Errorf("%s: Text = %q, want halo", name, got)
		}
	}
}

func TestUnwrapMessageNilSafe(t *testing.T) {
	if UnwrapMessage(nil) != nil {
		t.Error("UnwrapMessage(nil) != nil")
	}
	if Text(nil) != "" {
		t.Error("Text(nil) != empty")
	}
}
