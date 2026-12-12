package antirevoke

import (
	"testing"

	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	waTypes "go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

func TestIsRevoke(t *testing.T) {
	revoke := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_REVOKE.Enum(),
	}}
	if !isRevoke(revoke) {
		t.Error("revoke message not detected")
	}

	edit := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
	}}
	if isRevoke(edit) {
		t.Error("edit message reported as revoke")
	}
	if isRevoke(&waE2E.Message{Conversation: proto.String("halo")}) {
		t.Error("plain message reported as revoke")
	}
	if isRevoke(nil) {
		t.Error("nil reported as revoke")
	}
}

func TestSameChat(t *testing.T) {
	group := waTypes.NewJID("1203630", waTypes.GroupServer)
	tests := []struct {
		remote string
		want   bool
	}{
		{"1203630@g.us", true},
		{"1203630:12@g.us", true}, // device suffix ignored
		{"999@g.us", false},
		{"1203630@s.whatsapp.net", false},
	}
	for _, tt := range tests {
		if got := sameChat(tt.remote, group); got != tt.want {
			t.Errorf("sameChat(%q) = %v, want %v", tt.remote, got, tt.want)
		}
	}
}
