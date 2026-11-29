package database

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

func TestImportLegacyFilters(t *testing.T) {
	openTestDB(t)

	legacyPath := filepath.Join(t.TempDir(), "legacy.db")
	legacy, err := sql.Open("sqlite3", legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`CREATE TABLE filters (group_id TEXT, key TEXT, content TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`INSERT INTO filters VALUES ('1@g.us', 'rules', 'Baca rules')`); err != nil {
		t.Fatal(err)
	}
	legacy.Close()

	ImportLegacy(legacyPath)
	if got := LoadFilters()["1@g.us"]["rules"]; got != "Baca rules" {
		t.Errorf("imported filter = %q", got)
	}

	// A second import must not duplicate rows.
	ImportLegacy(legacyPath)
	if got := count(t, colFilters); got != 1 {
		t.Errorf("got %d filters after re-import, want 1", got)
	}
}
