package database

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tests"
)

func openTestDB(t *testing.T) {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "pb")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	app, err := tests.NewTestAppWithConfig(core.BaseAppConfig{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Cleanup() })

	App = app.BaseApp
	if err := ensureCollections(app.BaseApp); err != nil {
		t.Fatal(err)
	}
}

func count(t *testing.T, collection string) int {
	t.Helper()
	col, err := App.FindCollectionByNameOrId(collection)
	if err != nil {
		t.Fatal(err)
	}
	records, err := App.FindAllRecords(col)
	if err != nil {
		t.Fatal(err)
	}
	return len(records)
}

func TestTrackUserIdentityGrows(t *testing.T) {
	openTestDB(t)

	TrackUser("", "111@lid", "Ani")
	TrackUser("628@s.whatsapp.net", "111@lid", "Ani Baru")

	if got := count(t, colUsers); got != 1 {
		t.Fatalf("got %d users, want 1", got)
	}
	rec, ok := findOne(colUsers, "lid = {:lid}", map[string]any{"lid": "111@lid"})
	if !ok {
		t.Fatal("user not found by lid")
	}
	if rec.GetString("jid") != "628@s.whatsapp.net" || rec.GetString("push_name") != "Ani Baru" {
		t.Errorf("user = jid %q name %q", rec.GetString("jid"), rec.GetString("push_name"))
	}
}

func TestUpdatePushNameSkipsStrangers(t *testing.T) {
	openTestDB(t)

	UpdatePushName("222@s.whatsapp.net", "", "Orang")
	if got := count(t, colUsers); got != 0 {
		t.Fatalf("push name event created %d users, want 0", got)
	}

	TrackUser("222@s.whatsapp.net", "", "Lama")
	UpdatePushName("222@s.whatsapp.net", "", "Baru")
	rec, _ := findOne(colUsers, "jid = {:jid}", map[string]any{"jid": "222@s.whatsapp.net"})
	if rec.GetString("push_name") != "Baru" {
		t.Errorf("push name = %q, want Baru", rec.GetString("push_name"))
	}
}

func TestTrackGroupNameUpdates(t *testing.T) {
	openTestDB(t)

	TrackGroup("1@g.us", "", "")
	TrackGroup("1@g.us", "", "Grup Baru")

	if got := count(t, colGroups); got != 1 {
		t.Fatalf("got %d groups, want 1", got)
	}
	rec, _ := findOne(colGroups, "jid = {:jid}", map[string]any{"jid": "1@g.us"})
	if rec.GetString("name") != "Grup Baru" {
		t.Errorf("group name = %q", rec.GetString("name"))
	}
}

func TestFilterSaveDelete(t *testing.T) {
	openTestDB(t)

	SaveFilter("1@g.us", "rules", "Baca rules")
	SaveFilter("1@g.us", "rules", "Sudah dibaca")
	SaveFilter("1@g.us", "halo", "Hai")

	if got := count(t, colFilters); got != 2 {
		t.Fatalf("got %d filters, want 2", got)
	}
	filters := LoadFilters()
	if filters["1@g.us"]["rules"] != "Sudah dibaca" {
		t.Errorf("filter content = %q", filters["1@g.us"]["rules"])
	}

	DeleteFilter("1@g.us", "rules")
	if got := count(t, colFilters); got != 1 {
		t.Errorf("got %d filters after delete, want 1", got)
	}
}

func TestRunningIntent(t *testing.T) {
	openTestDB(t)

	if LoadRunning() {
		t.Fatal("fresh database reports running")
	}

	SaveRunning(true)
	if !LoadRunning() {
		t.Fatal("running=true was not saved")
	}
	SaveRunning(true)
	if got := count(t, colSettings); got != 1 {
		t.Fatalf("got %d settings rows, want 1", got)
	}

	SaveRunning(false)
	if LoadRunning() {
		t.Fatal("running=false was not saved")
	}
}
