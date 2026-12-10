package group

import "testing"

func TestParseGreetingOption(t *testing.T) {
	tests := []struct {
		arg            string
		welcome, leave bool
		ok             bool
	}{
		{"welcome", true, false, true},
		{"WELCOME", true, false, true},
		{"sambutan", true, false, true},
		{"leave", false, true, true},
		{"keluar", false, true, true},
		{"both", true, true, true},
		{"semua", true, true, true},
		{"", false, false, false},
		{"leveling", false, false, false},
	}
	for _, tt := range tests {
		opt, ok := parseGreetingOption(tt.arg)
		if ok != tt.ok || opt.welcome != tt.welcome || opt.leave != tt.leave {
			t.Errorf("parseGreetingOption(%q) = (%+v, %v), want (%v, %v, %v)",
				tt.arg, opt, ok, tt.welcome, tt.leave, tt.ok)
		}
	}
}

// A single-feature option must leave the other switch nil, or /enable welcome
// would silently disable leave.
func TestGreetingOptionPointers(t *testing.T) {
	welcomeOnly, _ := parseGreetingOption("welcome")
	if welcomeOnly.welcomePtr() == nil || welcomeOnly.leavePtr() != nil {
		t.Errorf("welcome pointers = (%v, %v), want (set, nil)",
			welcomeOnly.welcomePtr(), welcomeOnly.leavePtr())
	}

	off := welcomeOnly.welcomePtr(false)
	if off == nil || *off {
		t.Errorf("welcomePtr(false) = %v, want pointer to false", off)
	}

	both, _ := parseGreetingOption("both")
	if both.label() != "welcome* dan *leave" {
		t.Errorf("both label = %q", both.label())
	}
}
