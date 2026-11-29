package database

import (
	"database/sql"
	"log"
	"os"

	_ "github.com/mattn/go-sqlite3"
)

// ImportLegacy copies filters from the pre-PocketBase bot.db once, so groups
// that already configured keywords do not lose them in the switch. It only
// runs when PocketBase has no filters yet and the old file exists.
func ImportLegacy(path string) {
	if App == nil || path == "" {
		return
	}
	if _, err := os.Stat(path); err != nil {
		return
	}
	if col, err := App.FindCollectionByNameOrId(colFilters); err == nil {
		if records, err := App.FindAllRecords(col); err == nil && len(records) > 0 {
			return
		}
	}

	legacy, err := sql.Open("sqlite3", "file:"+path+"?mode=ro")
	if err != nil {
		log.Printf("database: open legacy db: %v", err)
		return
	}
	defer legacy.Close()

	rows, err := legacy.Query("SELECT group_id, key, content FROM filters")
	if err != nil {
		return // no filters table: nothing to import
	}
	defer rows.Close()

	imported := 0
	for rows.Next() {
		var groupID, key, content string
		if err := rows.Scan(&groupID, &key, &content); err != nil {
			log.Printf("database: read legacy filter: %v", err)
			return
		}
		SaveFilter(groupID, key, content)
		imported++
	}
	if imported > 0 {
		log.Printf("database: imported %d filters from %s", imported, path)
	}
}
