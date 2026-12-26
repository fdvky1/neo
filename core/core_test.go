package core

import (
	"strings"
	"testing"

	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func TestParseCommand(t *testing.T) {
	prefixes := []string{"!", "/", "."}
	tests := []struct {
		text       string
		wantPrefix string
		wantCmd    string
		wantArgs   int
		wantOK     bool
	}{
		{"!sticker Bot|Saya -a", "!", "sticker", 2, true},
		{"$ printf 'hi there'", "$", "exec", 3, true},
		{".YT https://youtu.be/x", ".", "yt", 1, true},
		{". yt https://youtu.be/txE3m_00O04?list=RDjo3KsaZ-BdA", ".", "yt", 1, true},
		{"  . yt https://youtu.be/txE3m_00O04?list=RDjo3KsaZ-BdA", ".", "yt", 1, true},
		{".​yt https://youtu.be/x", ".", "yt", 1, true},
		{"​. yt https://youtu.be/x", ".", "yt", 1, true},
		{". meme ketika bug|tapi lulus build", ".", "meme", 4, true},
		{".​sticker My Pack|Saya -a", ".", "sticker", 3, true},
		{"/kbbi rumah tangga", "/", "kbbi", 2, true},
		{"..", ".", ".", 0, true},
		{"halo semua", "", "", 0, false},
		{"!", "", "", 0, false},
		{"", "", "", 0, false},
	}
	for _, tt := range tests {
		prefix, cmd, args, ok := parseCommand(tt.text, prefixes)
		if prefix != tt.wantPrefix || cmd != tt.wantCmd || len(args) != tt.wantArgs || ok != tt.wantOK {
			t.Errorf("parseCommand(%q) = (%q, %q, %d args, %v), want (%q, %q, %d args, %v)",
				tt.text, prefix, cmd, len(args), ok, tt.wantPrefix, tt.wantCmd, tt.wantArgs, tt.wantOK)
		}
	}
}

func TestCommandDetail(t *testing.T) {
	cmd := &Command{
		Name:        "yt",
		Aliases:     []string{"youtube"},
		Description: "unduh video",
		Usage:       "yt <url>",
		Example:     "yt https://youtu.be/x",
		Permissions: []Permission{PermissionGroupOnly},
	}

	got := cmd.Detail("!")
	for _, want := range []string{"!yt", "unduh video", "youtube", "*Cara pakai:* !yt <url>", "*Contoh:* !yt https://youtu.be/x", "*Hanya:* grup"} {
		if !strings.Contains(got, want) {
			t.Errorf("Detail() missing %q in:\n%s", want, got)
		}
	}
}

func TestLooksLikeCommand(t *testing.T) {
	for text, want := range map[string]bool{
		"sticker": true, "yt": true, "..": false, "": false, "5": false,
		"123": false, "...": false,
	} {
		if got := looksLikeCommand(text); got != want {
			t.Errorf("looksLikeCommand(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestPermissionTextGroupAdmin(t *testing.T) {
	got := permissionText([]Permission{PermissionGroupOnly, PermissionGroupAdmin})
	if got != "grup, admin grup" {
		t.Errorf("permissionText = %q", got)
	}
}

// The admin lookup needs a live client; without one it must deny rather than
// panic, and a non-group event must be rejected before any lookup.
func TestGroupAdminPermissionWithoutClient(t *testing.T) {
	cmd := &Command{Name: "enable", Permissions: []Permission{PermissionGroupAdmin}}

	dm := &events.Message{Info: types.MessageInfo{IsGroup: false}}
	if msg := CheckCommandPermissions(nil, cmd, dm); msg == "" {
		t.Error("group-admin command allowed in a DM")
	}

	group := &events.Message{Info: types.MessageInfo{IsGroup: true}}
	if msg := CheckCommandPermissions(nil, cmd, group); msg == "" {
		t.Error("group-admin command allowed without a client to verify admin status")
	}
}
