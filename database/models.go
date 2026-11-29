package database

import "gorm.io/gorm"

type Filter struct {
	gorm.Model
	Key     string `gorm:"type:varchar(255);uniqueIndex:idx_group_key"`
	GroupID string `gorm:"type:varchar(255);uniqueIndex:idx_group_key"`
	Content string `gorm:"type:text"`
}

// User is a person who has sent the bot at least one command.
type User struct {
	gorm.Model
	JID      string `gorm:"column:jid;type:varchar(255);index"`
	LID      string `gorm:"column:lid;type:varchar(255);index"`
	PushName string `gorm:"column:push_name;type:varchar(255)"`
}

// Group is a group the bot is in.
type Group struct {
	gorm.Model
	JID  string `gorm:"column:jid;type:varchar(255);index"`
	LID  string `gorm:"column:lid;type:varchar(255);index"`
	Name string `gorm:"column:name;type:varchar(255)"`
}

func AutoMigrate() {
	DB.AutoMigrate(&Filter{}, &User{}, &Group{})
}
