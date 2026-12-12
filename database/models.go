package database

import "github.com/pocketbase/pocketbase/core"

// Filter is a group keyword auto-reply.
type Filter struct {
	GroupID string
	Key     string
	Content string
}

// "users" is taken by PocketBase's own auth collection, hence the wa_ prefix.
const (
	colFilters  = "filters"
	colUsers    = "wa_users"
	colGroups   = "wa_groups"
	colSettings = "settings"
)

// ensureCollections creates the app's collections on first run and leaves
// existing ones untouched, so dashboard edits survive restarts. New fields are
// still added to existing collections, so upgrades keep working.
func ensureCollections(app *core.BaseApp) error {
	collections := []func() *core.Collection{
		newFilterCollection,
		newUserCollection,
		newGroupCollection,
		newSettingsCollection,
	}
	for _, build := range collections {
		col := build()
		existing, err := app.FindCollectionByNameOrId(col.Name)
		if err != nil {
			if err := app.Save(col); err != nil {
				return err
			}
			continue
		}
		if addMissingFields(existing, col) {
			if err := app.Save(existing); err != nil {
				return err
			}
		}
	}
	return nil
}

// addMissingFields copies fields the current schema does not have yet. It
// reports whether anything changed. Field names are unique, so the freshly
// built definition is the source of truth.
func addMissingFields(current, wanted *core.Collection) bool {
	changed := false
	for _, field := range wanted.Fields {
		if current.Fields.GetByName(field.GetName()) != nil {
			continue
		}
		current.Fields.Add(field)
		changed = true
	}
	return changed
}

func newFilterCollection() *core.Collection {
	col := core.NewBaseCollection(colFilters)
	col.Fields.Add(
		&core.TextField{Name: "group_id", Required: true, Max: 255},
		&core.TextField{Name: "key", Required: true, Max: 255},
		&core.TextField{Name: "content", Max: 5000},
	)
	col.AddIndex("idx_filters_group_key", true, "group_id, key", "")
	col.AddIndex("idx_filters_group", false, "group_id", "")
	return col
}

func newUserCollection() *core.Collection {
	col := core.NewBaseCollection(colUsers)
	col.Fields.Add(
		&core.TextField{Name: "jid", Max: 255, Presentable: true},
		&core.TextField{Name: "lid", Max: 255},
		&core.TextField{Name: "push_name", Max: 255, Presentable: true},
		// AFK state, set by "brb <reason>" and cleared on the next message.
		&core.BoolField{Name: "afk"},
		&core.TextField{Name: "afk_reason", Max: 1000},
	)
	col.AddIndex("idx_users_jid", false, "jid", "")
	col.AddIndex("idx_users_lid", false, "lid", "")
	return col
}

// newSettingsCollection is a single fixed-id row holding bot-wide state, so a
// restart can restore whether the bot was running. Singleton: created here
// with a known id, only ever updated from there.
func newSettingsCollection() *core.Collection {
	col := core.NewBaseCollection(colSettings)
	col.Fields.Add(
		&core.BoolField{Name: "running"},
		&core.TextField{Name: "broadcast", Max: 4096},
		&core.BoolField{Name: "broadcast_group_only"},
	)
	return col
}

func newGroupCollection() *core.Collection {
	col := core.NewBaseCollection(colGroups)
	col.Fields.Add(
		&core.TextField{Name: "jid", Max: 255},
		&core.TextField{Name: "lid", Max: 255},
		&core.TextField{Name: "name", Max: 255, Presentable: true},
		// Greeting switches and texts, edited by /enable, /disable and /set.
		&core.BoolField{Name: "welcome"},
		&core.BoolField{Name: "leave"},
		&core.TextField{Name: "welcome_text", Max: 2000},
		&core.TextField{Name: "leave_text", Max: 2000},
		// Anti-revoke resends messages a member deletes.
		&core.BoolField{Name: "anti_revoke"},
	)
	col.AddIndex("idx_groups_jid", false, "jid", "")
	col.AddIndex("idx_groups_lid", false, "lid", "")
	return col
}
