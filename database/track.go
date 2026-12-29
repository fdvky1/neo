package database

import (
	"log"
	"sync"

	"github.com/pocketbase/pocketbase/core"
)

// trackMu serializes the find-then-write upserts: messages are handled in
// parallel goroutines, so without it the same row can be inserted twice.
var trackMu sync.Mutex

// findByIdentity matches a record on whichever of the two addresses is known.
func findByIdentity(collection, jid, lid string) (*core.Record, bool) {
	switch {
	case jid != "" && lid != "":
		return findOne(collection, "jid = {:jid} || lid = {:lid}", map[string]any{"jid": jid, "lid": lid})
	case jid != "":
		return findOne(collection, "jid = {:jid}", map[string]any{"jid": jid})
	case lid != "":
		return findOne(collection, "lid = {:lid}", map[string]any{"lid": lid})
	}
	return nil, false
}

func findOne(collection, filter string, params map[string]any) (*core.Record, bool) {
	rec, err := App.FindFirstRecordByFilter(collection, filter, params)
	return rec, err == nil
}

// findOrNew returns the matching record, or a new unsaved one for the
// collection so callers can create it by saving.
func findOrNew(collection, filter string, params map[string]any) *core.Record {
	if rec, found := findOne(collection, filter, params); found {
		return rec
	}
	col, err := App.FindCollectionByNameOrId(collection)
	if err != nil {
		log.Printf("database: collection %s: %v", collection, err)
		return nil
	}
	return core.NewRecord(col)
}

// findGroup returns the group row keyed by its JID.
func findGroup(jid string) (*core.Record, bool) {
	return findOne(colGroups, "jid = {:jid}", map[string]any{"jid": jid})
}

// groupRecord returns the group row, or a new unsaved one with its JID set.
func groupRecord(jid string) *core.Record {
	rec := findOrNew(colGroups, "jid = {:jid}", map[string]any{"jid": jid})
	if rec != nil && rec.IsNew() {
		rec.Set("jid", jid)
	}
	return rec
}

// TrackUser records a command sender, creating the record on first sight.
func TrackUser(jid, lid, pushName string) {
	if App == nil || (jid == "" && lid == "") {
		return
	}
	trackMu.Lock()
	defer trackMu.Unlock()

	if rec, found := findByIdentity(colUsers, jid, lid); found {
		updateIdentity(rec, jid, lid, "push_name", pushName)
		return
	}
	createRecord(colUsers, map[string]any{"jid": jid, "lid": lid, "push_name": pushName})
}

// UpdatePushName refreshes the name of a known user without adding people who
// never used the bot.
func UpdatePushName(jid, lid, pushName string) {
	if App == nil || pushName == "" {
		return
	}
	trackMu.Lock()
	defer trackMu.Unlock()

	rec, found := findByIdentity(colUsers, jid, lid)
	if !found || rec.GetString("push_name") == pushName {
		return
	}
	rec.Set("push_name", pushName)
	saveRecord(rec)
}

// TrackGroup records a group and keeps its name current.
//
// shortcut: whatsmeow exposes no group-level LID, so Group.LID stays empty;
// fill it when the library surfaces a group lid.
func TrackGroup(jid, lid, name string) {
	if App == nil || (jid == "" && lid == "") {
		return
	}
	trackMu.Lock()
	defer trackMu.Unlock()

	rec, found := findByIdentity(colGroups, jid, lid)
	if !found {
		createRecord(colGroups, map[string]any{"jid": jid, "lid": lid, "name": name})
		return
	}
	updateIdentity(rec, jid, lid, "name", name)
}

// updateIdentity fills the address columns that are still empty and replaces a
// changed name; existing values are never overwritten with blanks. It only
// writes when something changed, so tracking every command does not hammer
// the database.
func updateIdentity(rec *core.Record, jid, lid, nameField, name string) {
	changed := false
	if rec.GetString("jid") == "" && jid != "" {
		rec.Set("jid", jid)
		changed = true
	}
	if rec.GetString("lid") == "" && lid != "" {
		rec.Set("lid", lid)
		changed = true
	}
	if name != "" && name != rec.GetString(nameField) {
		rec.Set(nameField, name)
		changed = true
	}
	if changed {
		saveRecord(rec)
	}
}

func createRecord(collection string, fields map[string]any) {
	col, err := App.FindCollectionByNameOrId(collection)
	if err != nil {
		log.Printf("database: collection %s: %v", collection, err)
		return
	}
	rec := core.NewRecord(col)
	for key, value := range fields {
		if s, ok := value.(string); ok && s == "" {
			continue
		}
		rec.Set(key, value)
	}
	saveRecord(rec)
}

func saveRecord(rec *core.Record) {
	if err := App.Save(rec); err != nil {
		log.Printf("database: save %s: %v", rec.Collection().Name, err)
	}
}
