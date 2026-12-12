package database

import "testing"

func TestAFKRoundTrip(t *testing.T) {
	openTestDB(t)

	// A never-seen user is present.
	if state := LoadAFK("628@s.whatsapp.net", ""); state.Enabled {
		t.Fatalf("fresh AFK = %+v, want present", state)
	}

	SetAFK("628@s.whatsapp.net", "", "Budi", true, "makan dulu")
	state := LoadAFK("628@s.whatsapp.net", "")
	if !state.Enabled || state.Reason != "makan dulu" {
		t.Fatalf("AFK = %+v, want enabled with reason", state)
	}

	// Disabling clears the reason too.
	SetAFK("628@s.whatsapp.net", "", "Budi", false, "")
	state = LoadAFK("628@s.whatsapp.net", "")
	if state.Enabled || state.Reason != "" {
		t.Fatalf("AFK after clear = %+v", state)
	}
	if got := count(t, colUsers); got != 1 {
		t.Fatalf("got %d users, want 1", got)
	}
}

func TestAFKMatchesLID(t *testing.T) {
	openTestDB(t)

	SetAFK("", "111@lid", "Ani", true, "tidur")
	if state := LoadAFK("", "111@lid"); !state.Enabled || state.Reason != "tidur" {
		t.Fatalf("AFK by lid = %+v", state)
	}
}

func TestAntiRevokeRoundTrip(t *testing.T) {
	openTestDB(t)

	if AntiRevokeEnabled("9@g.us") {
		t.Fatal("anti-revoke on for an unknown group")
	}
	SetAntiRevoke("9@g.us", true)
	if !AntiRevokeEnabled("9@g.us") {
		t.Fatal("anti-revoke did not turn on")
	}
	SetAntiRevoke("9@g.us", false)
	if AntiRevokeEnabled("9@g.us") {
		t.Fatal("anti-revoke did not turn off")
	}
	if got := count(t, colGroups); got != 1 {
		t.Fatalf("got %d group rows, want 1", got)
	}
}
