package database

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

	rec := findOrNew(colGroups, "jid = {:jid}", map[string]any{"jid": jid})
	if rec == nil {
		return
	}
	if rec.IsNew() {
		rec.Set("jid", jid)
	} else if rec.GetBool("anti_revoke") == enabled {
		return
	}
	rec.Set("anti_revoke", enabled)
	saveRecord(rec)
}
