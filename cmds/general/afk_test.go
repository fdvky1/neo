package general

import "testing"

func TestParseBRB(t *testing.T) {
	tests := []struct {
		in     string
		reason string
		ok     bool
	}{
		{"brb", "", true},
		{"BRB", "", true},
		{"brb makan dulu", "makan dulu", true},
		{"brb\ttidur", "tidur", true},
		{"brb lagi", "lagi", true},
		{"brbkan", "", false},
		{"halo brb", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		reason, ok := parseBRB(tt.in)
		if ok != tt.ok || reason != tt.reason {
			t.Errorf("parseBRB(%q) = (%q, %v), want (%q, %v)", tt.in, reason, ok, tt.reason, tt.ok)
		}
	}
}

func TestIsAFKCommand(t *testing.T) {
	for _, cmd := range []string{"afk", "brb"} {
		if !isAFKCommand(cmd) {
			t.Errorf("isAFKCommand(%q) = false", cmd)
		}
	}
	if isAFKCommand("help") {
		t.Error("isAFKCommand(help) = true")
	}
}
