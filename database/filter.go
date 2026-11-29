package database

import "log"

// LoadFilters returns every saved filter grouped by chat ID.
func LoadFilters() map[string]map[string]string {
	cache := map[string]map[string]string{}
	if App == nil {
		return cache
	}
	col, err := App.FindCollectionByNameOrId(colFilters)
	if err != nil {
		log.Printf("database: collection %s: %v", colFilters, err)
		return cache
	}
	records, err := App.FindAllRecords(col)
	if err != nil {
		log.Printf("database: load filters: %v", err)
		return cache
	}
	for _, rec := range records {
		chatID := rec.GetString("group_id")
		if cache[chatID] == nil {
			cache[chatID] = map[string]string{}
		}
		cache[chatID][rec.GetString("key")] = rec.GetString("content")
	}
	return cache
}

// SaveFilter creates or overwrites the reply for a keyword in a chat.
func SaveFilter(chatID, key, content string) {
	rec, found := findOne(colFilters, "group_id = {:gid} && key = {:key}",
		map[string]any{"gid": chatID, "key": key})
	if found {
		rec.Set("content", content)
		saveRecord(rec)
		return
	}
	createRecord(colFilters, map[string]any{"group_id": chatID, "key": key, "content": content})
}

// DeleteFilter removes a keyword reply from a chat.
func DeleteFilter(chatID, key string) {
	rec, found := findOne(colFilters, "group_id = {:gid} && key = {:key}",
		map[string]any{"gid": chatID, "key": key})
	if !found {
		return
	}
	if err := App.Delete(rec); err != nil {
		log.Printf("database: delete filter: %v", err)
	}
}
