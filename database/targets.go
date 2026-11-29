package database

// Targets are the chats a broadcast can reach, as raw JID strings.
type Targets struct {
	Groups []string
	Users  []string
}

// LoadTargets returns every recorded group and user. Entries without a
// phone-number JID are skipped: a bare LID cannot be messaged as a user.
func LoadTargets() (Targets, error) {
	t := Targets{}
	if App == nil {
		return t, nil
	}

	groups, err := App.FindAllRecords(colGroups)
	if err != nil {
		return t, err
	}
	for _, rec := range groups {
		if jid := rec.GetString("jid"); jid != "" {
			t.Groups = append(t.Groups, jid)
		}
	}

	users, err := App.FindAllRecords(colUsers)
	if err != nil {
		return t, err
	}
	for _, rec := range users {
		if jid := rec.GetString("jid"); jid != "" {
			t.Users = append(t.Users, jid)
		}
	}

	return t, nil
}
