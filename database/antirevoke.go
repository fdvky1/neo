package database

import (
	"log"

	"github.com/pocketbase/pocketbase/core"
)

// AntiRevokeEnabled reports whether a group has anti-revoke switched on.
func AntiRevokeEnabled(jid string) bool {
	if App == nil || jid == "" {
		return false
	}
	rec, found := findOne(colGroups, "jid = {:jid}", map[string]any{"jid": jid})
	return found && rec.GetBool("anti_revoke")
}

// SetAntiRevoke flips a group's anti-revoke switch, creating the row on first
// use so a group that was never configured can enable it.
func SetAntiRevoke(jid string, enabled bool) {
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
		rec.Set("anti_revoke", enabled)
		saveRecord(rec)
		return
	}
	if rec.GetBool("anti_revoke") == enabled {
		return
	}
	rec.Set("anti_revoke", enabled)
	saveRecord(rec)
}
