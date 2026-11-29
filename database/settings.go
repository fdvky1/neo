package database

import (
	"log"

	"github.com/pocketbase/pocketbase/core"
)

// settingsID is the fixed id of the single settings row, so the bot never has
// to look it up by filter.
const settingsID = "botsettings0001"

// LoadRunning reports whether the bot was running when the process last
// stopped. Missing row (first start) means stopped.
func LoadRunning() bool {
	rec, found := findOne(colSettings, "id = {:id}", map[string]any{"id": settingsID})
	return found && rec.GetBool("running")
}

// SaveRunning persists the start/stop intent so a restart restores it.
func SaveRunning(running bool) {
	rec, found := findOne(colSettings, "id = {:id}", map[string]any{"id": settingsID})
	if found {
		if rec.GetBool("running") == running {
			return
		}
		rec.Set("running", running)
		saveRecord(rec)
		return
	}

	col, err := App.FindCollectionByNameOrId(colSettings)
	if err != nil {
		log.Printf("database: collection %s: %v", colSettings, err)
		return
	}
	rec = core.NewRecord(col)
	rec.Id = settingsID
	rec.Set("running", running)
	saveRecord(rec)
}

// BroadcastSettings is the dashboard's broadcast form state.
type BroadcastSettings struct {
	Text      string `json:"text"`
	GroupOnly bool   `json:"groupOnly"`
}

// LoadBroadcast returns the last broadcast draft held in the dashboard.
func LoadBroadcast() BroadcastSettings {
	rec, found := findOne(colSettings, "id = {:id}", map[string]any{"id": settingsID})
	if !found {
		return BroadcastSettings{}
	}
	return BroadcastSettings{
		Text:      rec.GetString("broadcast"),
		GroupOnly: rec.GetBool("broadcast_group_only"),
	}
}

// SaveBroadcast stores the dashboard's broadcast draft.
func SaveBroadcast(s BroadcastSettings) {
	rec, found := findOne(colSettings, "id = {:id}", map[string]any{"id": settingsID})
	if found {
		rec.Set("broadcast", s.Text)
		rec.Set("broadcast_group_only", s.GroupOnly)
		saveRecord(rec)
		return
	}
	col, err := App.FindCollectionByNameOrId(colSettings)
	if err != nil {
		log.Printf("database: collection %s: %v", colSettings, err)
		return
	}
	rec = core.NewRecord(col)
	rec.Id = settingsID
	rec.Set("broadcast", s.Text)
	rec.Set("broadcast_group_only", s.GroupOnly)
	saveRecord(rec)
}
