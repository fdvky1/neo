package database

// AFK is a user's away state. A missing row or a false Enabled means present.
type AFK struct {
	Enabled bool
	Reason  string
}

// LoadAFK returns a user's AFK state. A user never seen before is present.
// Reads do not take trackMu: it only serializes find-then-write upserts, and
// this runs on every incoming message.
func LoadAFK(jid, lid string) AFK {
	if App == nil || (jid == "" && lid == "") {
		return AFK{}
	}
	rec, found := findByIdentity(colUsers, jid, lid)
	if !found {
		return AFK{}
	}
	return AFK{Enabled: rec.GetBool("afk"), Reason: rec.GetString("afk_reason")}
}

// LoadAFKAny matches a single identity (phone number or LID) against either
// column, for callers like a mention that only know one address. It returns
// the first matching row's state and its push name.
func LoadAFKAny(identity string) (AFK, string) {
	if App == nil || identity == "" {
		return AFK{}, ""
	}
	rec, found := findOne(colUsers, "jid = {:id} || lid = {:id}", map[string]any{"id": identity})
	if !found {
		return AFK{}, ""
	}
	state := AFK{Enabled: rec.GetBool("afk"), Reason: rec.GetString("afk_reason")}
	return state, rec.GetString("push_name")
}

// LookupUserPushName returns the last known push name for a sender, or "".
func LookupUserPushName(jid, lid string) string {
	if App == nil || (jid == "" && lid == "") {
		return ""
	}
	trackMu.Lock()
	defer trackMu.Unlock()

	rec, found := findByIdentity(colUsers, jid, lid)
	if !found {
		return ""
	}
	return rec.GetString("push_name")
}

// SetAFK turns a user's AFK state on or off, creating the user row when the
// caller was never tracked. The reason is ignored when disabling.
func SetAFK(jid, lid, pushName string, enabled bool, reason string) {
	if App == nil || (jid == "" && lid == "") {
		return
	}
	trackMu.Lock()
	defer trackMu.Unlock()

	rec, found := findByIdentity(colUsers, jid, lid)
	if !found {
		fields := map[string]any{"jid": jid, "lid": lid, "push_name": pushName, "afk": enabled}
		if enabled {
			fields["afk_reason"] = reason
		}
		createRecord(colUsers, fields)
		return
	}

	changed := false
	set := func(field string, value any, same bool) {
		if same {
			return
		}
		rec.Set(field, value)
		changed = true
	}
	set("afk", enabled, rec.GetBool("afk") == enabled)
	if enabled {
		set("afk_reason", reason, rec.GetString("afk_reason") == reason)
	} else {
		set("afk_reason", "", rec.GetString("afk_reason") == "")
	}
	if pushName != "" {
		set("push_name", pushName, rec.GetString("push_name") == pushName)
	}
	if changed {
		saveRecord(rec)
	}
}
