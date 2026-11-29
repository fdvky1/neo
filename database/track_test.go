package database

import (
	"path/filepath"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openTestDB(t *testing.T) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	DB = db
	Cache = nil // each test starts uncached unless it sets up its own server
	AutoMigrate()
}

func TestTrackUserIdentityGrows(t *testing.T) {
	openTestDB(t)

	TrackUser("", "111@lid", "Ani")
	TrackUser("628@s.whatsapp.net", "111@lid", "Ani Baru")

	var users []User
	DB.Find(&users)
	if len(users) != 1 {
		t.Fatalf("got %d users, want 1", len(users))
	}
	if users[0].JID != "628@s.whatsapp.net" || users[0].LID != "111@lid" || users[0].PushName != "Ani Baru" {
		t.Errorf("user = %+v", users[0])
	}
}

func TestUpdatePushNameSkipsStrangers(t *testing.T) {
	openTestDB(t)

	UpdatePushName("222@s.whatsapp.net", "", "Orang")
	var users []User
	DB.Find(&users)
	if len(users) != 0 {
		t.Fatalf("push name event created %d users, want 0", len(users))
	}

	TrackUser("222@s.whatsapp.net", "", "Lama")
	UpdatePushName("222@s.whatsapp.net", "", "Baru")
	DB.First(&users, 1)
	if users[0].PushName != "Baru" {
		t.Errorf("push name = %q, want Baru", users[0].PushName)
	}
}

func TestTrackGroupNameUpdates(t *testing.T) {
	openTestDB(t)

	TrackGroup("1@g.us", "", "")
	TrackGroup("1@g.us", "", "Grup Baru")

	var groups []Group
	DB.Find(&groups)
	if len(groups) != 1 {
		t.Fatalf("got %d groups, want 1", len(groups))
	}
	if groups[0].Name != "Grup Baru" {
		t.Errorf("group name = %q", groups[0].Name)
	}
}
