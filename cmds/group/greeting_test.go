package group

import "testing"

func TestParseGreetingOption(t *testing.T) {
	tests := []struct {
		arg                 string
		welcome, leave, rev bool
		ok                  bool
	}{
		{"welcome", true, false, false, true},
		{"WELCOME", true, false, false, true},
		{"sambutan", true, false, false, true},
		{"leave", false, true, false, true},
		{"keluar", false, true, false, true},
		{"antirevoke", false, false, true, true},
		{"anti-revoke", false, false, true, true},
		{"both", true, true, false, true},
		{"semua", true, true, false, true},
		{"", false, false, false, false},
		{"leveling", false, false, false, false},
	}
	for _, tt := range tests {
		opt, ok := parseGreetingOption(tt.arg)
		if ok != tt.ok || opt.welcome != tt.welcome || opt.leave != tt.leave || opt.antiRevoke != tt.rev {
			t.Errorf("parseGreetingOption(%q) = (%+v, %v), want (%v, %v, %v, %v)",
				tt.arg, opt, ok, tt.welcome, tt.leave, tt.rev, tt.ok)
		}
	}
}

// A single-feature option must leave the other switch nil, or /enable welcome
// would silently disable leave.
func TestGreetingOptionPointers(t *testing.T) {
	welcomeOnly, _ := parseGreetingOption("welcome")
	if welcomeOnly.welcomePtr(true) == nil || welcomeOnly.leavePtr(true) != nil {
		t.Errorf("welcome pointers = (%v, %v), want (set, nil)",
			welcomeOnly.welcomePtr(true), welcomeOnly.leavePtr(true))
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
