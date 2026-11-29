package database

import (
	"log"
	"sync"

	"gorm.io/gorm"
)

// trackMu serializes the find-then-write upserts: messages are handled in
// parallel goroutines, so without it the same row can be inserted twice.
var trackMu sync.Mutex

// identityQuery matches a row on whichever of the two addresses is known.
func identityQuery(jid, lid string) (*gorm.DB, bool) {
	switch {
	case jid != "" && lid != "":
		return DB.Where("jid = ? OR lid = ?", jid, lid), true
	case jid != "":
		return DB.Where("jid = ?", jid), true
	case lid != "":
		return DB.Where("lid = ?", lid), true
	}
	return nil, false
}

func findUser(jid, lid string) (User, bool) {
	for _, key := range userKeys(jid, lid) {
		var u User
		if recall(key, &u) {
			return u, true
		}
	}
	q, ok := identityQuery(jid, lid)
	if !ok {
		return User{}, false
	}
	var u User
	if q.First(&u).Error != nil {
		return User{}, false
	}
	cacheUser(u)
	return u, true
}

func findGroup(jid, lid string) (Group, bool) {
	for _, key := range groupKeys(jid, lid) {
		var g Group
		if recall(key, &g) {
			return g, true
		}
	}
	q, ok := identityQuery(jid, lid)
	if !ok {
		return Group{}, false
	}
	var g Group
	if q.First(&g).Error != nil {
		return Group{}, false
	}
	cacheGroup(g)
	return g, true
}

func cacheUser(u User) {
	for _, key := range userKeys(u.JID, u.LID) {
		remember(key, u)
	}
}

func cacheGroup(g Group) {
	for _, key := range groupKeys(g.JID, g.LID) {
		remember(key, g)
	}
}

// TrackUser records a command sender, creating the row on first sight.
func TrackUser(jid, lid, pushName string) {
	if DB == nil || (jid == "" && lid == "") {
		return
	}
	trackMu.Lock()
	defer trackMu.Unlock()

	u, found := findUser(jid, lid)
	if !found {
		u = User{JID: jid, LID: lid, PushName: pushName}
		if err := DB.Create(&u).Error; err != nil {
			log.Printf("database: save user: %v", err)
			return
		}
		cacheUser(u)
		return
	}
	updateUser(u, jid, lid, pushName)
}

func updateUser(u User, jid, lid, pushName string) {
	updates := map[string]any{}
	if u.JID == "" && jid != "" {
		updates["jid"] = jid
		u.JID = jid
	}
	if u.LID == "" && lid != "" {
		updates["lid"] = lid
		u.LID = lid
	}
	if pushName != "" && pushName != u.PushName {
		updates["push_name"] = pushName
		u.PushName = pushName
	}
	if len(updates) == 0 {
		return
	}
	if err := DB.Model(&u).Updates(updates).Error; err != nil {
		log.Printf("database: update user: %v", err)
		return
	}
	cacheUser(u)
}

// UpdatePushName refreshes the name of a known user without adding people who
// never used the bot.
func UpdatePushName(jid, lid, pushName string) {
	if DB == nil || pushName == "" {
		return
	}
	trackMu.Lock()
	defer trackMu.Unlock()

	u, found := findUser(jid, lid)
	if !found || u.PushName == pushName {
		return
	}
	updateUser(u, "", "", pushName)
}

// TrackGroup records a group and keeps its name current.
//
// shortcut: whatsmeow exposes no group-level LID, so Group.LID stays empty;
// fill it when the library surfaces a group lid.
func TrackGroup(jid, lid, name string) {
	if DB == nil || (jid == "" && lid == "") {
		return
	}
	trackMu.Lock()
	defer trackMu.Unlock()

	g, found := findGroup(jid, lid)
	if !found {
		g = Group{JID: jid, LID: lid, Name: name}
		if err := DB.Create(&g).Error; err != nil {
			log.Printf("database: save group: %v", err)
			return
		}
		cacheGroup(g)
		return
	}
	updateGroup(g, jid, lid, name)
}

func updateGroup(g Group, jid, lid, name string) {
	updates := map[string]any{}
	if g.JID == "" && jid != "" {
		updates["jid"] = jid
		g.JID = jid
	}
	if g.LID == "" && lid != "" {
		updates["lid"] = lid
		g.LID = lid
	}
	if name != "" && name != g.Name {
		updates["name"] = name
		g.Name = name
	}
	if len(updates) == 0 {
		return
	}
	if err := DB.Model(&g).Updates(updates).Error; err != nil {
		log.Printf("database: update group: %v", err)
		return
	}
	cacheGroup(g)
}
