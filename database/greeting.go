package database

import (
	"log"

	"github.com/pocketbase/pocketbase/core"
)

// Greeting is a group's welcome/leave configuration. Empty texts mean the
// caller should fall back to its built-in defaults.
type Greeting struct {
	Welcome     bool
	Leave       bool
	WelcomeText string
	LeaveText   string
}

// LoadGreeting returns the greeting config for a group. A group that was never
// configured (or is not tracked yet) yields the zero value: both switches off.
func LoadGreeting(jid string) Greeting {
	if App == nil || jid == "" {
		return Greeting{}
	}
	rec, found := findOne(colGroups, "jid = {:jid}", map[string]any{"jid": jid})
	if !found {
		return Greeting{}
	}
	return Greeting{
		Welcome:     rec.GetBool("welcome"),
		Leave:       rec.GetBool("leave"),
		WelcomeText: rec.GetString("welcome_text"),
		LeaveText:   rec.GetString("leave_text"),
	}
}

// SetGreetingEnabled flips the greeting switches for a group. A nil pointer
// leaves that switch alone. The row is created on first use, because a join
// event can arrive for a group the bot has not stored a row for yet.
func SetGreetingEnabled(jid string, welcome, leave *bool) {
	if App == nil || jid == "" {
		return
	}
	trackMu.Lock()
	defer trackMu.Unlock()

	rec, found := findOne(colGroups, "jid = {:jid}", map[string]any{"jid": jid})
	if !found {
		col, err := App.FindCollectionByNameOrId(colGroups)
		if err != nil {
			log.Printf("database: collection %s: %v", colGroups, err)
			return
		}
		rec = core.NewRecord(col)
		rec.Set("jid", jid)
		if welcome != nil {
			rec.Set("welcome", *welcome)
		}
		if leave != nil {
			rec.Set("leave", *leave)
		}
		saveRecord(rec)
		return
	}

	changed := false
	if welcome != nil && rec.GetBool("welcome") != *welcome {
		rec.Set("welcome", *welcome)
		changed = true
	}
	if leave != nil && rec.GetBool("leave") != *leave {
		rec.Set("leave", *leave)
		changed = true
	}
	if changed {
		saveRecord(rec)
	}
}

// SetGreetingText stores a custom welcome/leave text. An empty text resets the
// group to the built-in default. field is "welcome_text" or "leave_text".
func SetGreetingText(jid, field, text string) {
	if App == nil || jid == "" || (field != "welcome_text" && field != "leave_text") {
		return
	}
	trackMu.Lock()
	defer trackMu.Unlock()

	rec, found := findOne(colGroups, "jid = {:jid}", map[string]any{"jid": jid})
	if !found {
		col, err := App.FindCollectionByNameOrId(colGroups)
		if err != nil {
			log.Printf("database: collection %s: %v", colGroups, err)
			return
		}
		rec = core.NewRecord(col)
		rec.Set("jid", jid)
	}
	if rec.GetString(field) == text {
		return
	}
	rec.Set(field, text)
	saveRecord(rec)
}

// LoadGroupName returns the last known name of a tracked group.
func LoadGroupName(jid string) string {
	if App == nil || jid == "" {
		return ""
	}
	rec, found := findOne(colGroups, "jid = {:jid}", map[string]any{"jid": jid})
	if !found {
		return ""
	}
	return rec.GetString("name")
}
