package database

import (
	"github.com/pocketbase/pocketbase/core"
)

// settingsID is the fixed id of the single settings row, so the bot never has
// to look it up by filter.
const settingsID = "botsettings0001"

func loadSettings() (*core.Record, bool) {
	return findOne(colSettings, "id = {:id}", map[string]any{"id": settingsID})
}

func settingsRecord() *core.Record {
	rec, found := loadSettings()
	if found {
		return rec
	}
	rec = findOrNew(colSettings, "id = {:id}", map[string]any{"id": settingsID})
	if rec != nil {
		rec.Id = settingsID
	}
	return rec
}

// LoadRunning reports whether the bot was running when the process last
// stopped. Missing row (first start) means stopped.
func LoadRunning() bool {
	rec, found := loadSettings()
	return found && rec.GetBool("running")
}

// SaveRunning persists the start/stop intent so a restart restores it.
func SaveRunning(running bool) {
	rec := settingsRecord()
	if rec == nil || (!rec.IsNew() && rec.GetBool("running") == running) {
		return
	}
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
	rec, found := loadSettings()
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
	rec := settingsRecord()
	if rec == nil {
		return
	}
	rec.Set("broadcast", s.Text)
	rec.Set("broadcast_group_only", s.GroupOnly)
	saveRecord(rec)
}
