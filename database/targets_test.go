package database

import "testing"

func TestLoadTargetsSkipsEmptyJIDs(t *testing.T) {
	openTestDB(t)

	if got, err := LoadTargets(); err != nil || len(got.Groups) != 0 || len(got.Users) != 0 {
		t.Fatalf("empty db targets = %+v, %v", got, err)
	}

	TrackGroup("1@g.us", "", "Satu")
	TrackGroup("", "2@lid", "Tanpa JID") // LID only: cannot be messaged as a user
	TrackUser("628@s.whatsapp.net", "", "Ani")
	TrackUser("", "111@lid", "Tanpa JID")

	got, err := LoadTargets()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Groups) != 1 || got.Groups[0] != "1@g.us" {
		t.Errorf("groups = %v", got.Groups)
	}
	if len(got.Users) != 1 || got.Users[0] != "628@s.whatsapp.net" {
		t.Errorf("users = %v", got.Users)
	}
}
