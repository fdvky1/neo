package database

import (
	"testing"

	"github.com/pocketbase/pocketbase/core"
)

func TestGreetingDefaultsOff(t *testing.T) {
	openTestDB(t)

	cfg := LoadGreeting("1@g.us")
	if cfg.Welcome || cfg.Leave || cfg.WelcomeText != "" || cfg.LeaveText != "" {
		t.Fatalf("fresh greeting = %+v, want zero value", cfg)
	}
}

func TestSetGreetingEnabledLeavesOtherSwitchAlone(t *testing.T) {
	openTestDB(t)

	on, off := true, false
	SetGreetingEnabled("1@g.us", &on, nil)
	if cfg := LoadGreeting("1@g.us"); !cfg.Welcome || cfg.Leave {
		t.Fatalf("after enabling welcome = %+v", cfg)
	}

	// Turning welcome off must not touch leave, and vice versa.
	SetGreetingEnabled("1@g.us", nil, &on)
	SetGreetingEnabled("1@g.us", &off, nil)
	if cfg := LoadGreeting("1@g.us"); cfg.Welcome || !cfg.Leave {
		t.Fatalf("after toggles = %+v", cfg)
	}

	if got := count(t, colGroups); got != 1 {
		t.Fatalf("got %d group rows, want 1", got)
	}
}

func TestSetGreetingEnabledCreatesRow(t *testing.T) {
	openTestDB(t)

	on := true
	SetGreetingEnabled("2@g.us", &on, &on)
	if got := count(t, colGroups); got != 1 {
		t.Fatalf("got %d group rows, want 1", got)
	}
	if cfg := LoadGreeting("2@g.us"); !cfg.Welcome || !cfg.Leave {
		t.Fatalf("greeting = %+v, want both on", cfg)
	}
}

func TestSetGreetingTextRoundTrip(t *testing.T) {
	openTestDB(t)

	SetGreetingText("3@g.us", "welcome_text", "Halo @%number%")
	SetGreetingText("3@g.us", "leave_text", "Bye %number%")

	cfg := LoadGreeting("3@g.us")
	if cfg.WelcomeText != "Halo @%number%" || cfg.LeaveText != "Bye %number%" {
		t.Fatalf("texts = %+v", cfg)
	}

	// Empty text resets to the default, which is represented as empty here.
	SetGreetingText("3@g.us", "welcome_text", "")
	if cfg := LoadGreeting("3@g.us"); cfg.WelcomeText != "" {
		t.Fatalf("welcome text = %q, want empty", cfg.WelcomeText)
	}
	if got := count(t, colGroups); got != 1 {
		t.Fatalf("got %d group rows, want 1", got)
	}
}

// Existing databases get the new greeting columns without losing their data.
func TestEnsureCollectionsAddsGreetingFields(t *testing.T) {
	openTestDB(t)

	col, err := App.FindCollectionByNameOrId(colGroups)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"welcome", "leave", "welcome_text", "leave_text"} {
		if col.Fields.GetByName(name) == nil {
			t.Errorf("field %q missing", name)
		}
	}
}

// addMissingFields is what upgrades an existing database: it must add the new
// columns while leaving the ones already there alone.
func TestAddMissingFields(t *testing.T) {
	current := core.NewBaseCollection(colGroups)
	current.Fields.Add(&core.TextField{Name: "jid", Max: 255})
	before := len(current.Fields)

	if !addMissingFields(current, newGroupCollection()) {
		t.Fatal("addMissingFields reported no change")
	}
	for _, name := range []string{"welcome", "leave", "welcome_text", "leave_text"} {
		if current.Fields.GetByName(name) == nil {
			t.Errorf("field %q not added", name)
		}
	}
	// The pre-existing field is not duplicated.
	matches := 0
	for _, f := range current.Fields {
		if f.GetName() == "jid" {
			matches++
		}
	}
	if matches != 1 {
		t.Errorf("jid field appears %d times, want 1", matches)
	}
	if len(current.Fields) <= before {
		t.Error("field list did not grow")
	}

	// Running again is a no-op, so a restart does not churn the schema.
	if addMissingFields(current, newGroupCollection()) {
		t.Error("second addMissingFields reported a change")
	}
}
