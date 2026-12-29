package database

import (
	"fmt"
	"log"
	"os"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	_ "github.com/pocketbase/pocketbase/migrations"
)

// App is the PocketBase instance owning the bot's tables (users, groups,
// filters) plus its admin dashboard. Nil until Init.
var App *core.BaseApp

// Init starts PocketBase on dataDir and creates the collections if missing.
func Init(dataDir string) {
	if dataDir == "" {
		dataDir = "pb_data"
	}
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		log.Fatalf("database: create data dir: %v", err)
	}

	app := core.NewBaseApp(core.BaseAppConfig{DataDir: dataDir})
	if err := app.Bootstrap(); err != nil {
		log.Fatalf("database: bootstrap: %v", err)
	}
	if err := app.RunSystemMigrations(); err != nil {
		log.Fatalf("database: system migrations: %v", err)
	}
	if err := ensureCollections(app); err != nil {
		log.Fatalf("database: collections: %v", err)
	}
	App = app
}

// ServeDashboard exposes the PocketBase admin UI and API on addr. Bind it to
// loopback or put it behind a reverse proxy: anyone reaching it can read and
// edit every user and group row.
func ServeDashboard(addr string) {
	if addr == "" || App == nil {
		return
	}
	go func() {
		err := apis.Serve(App, apis.ServeConfig{HttpAddr: addr, ShowStartBanner: true})
		if err != nil {
			log.Printf("database: dashboard server stopped: %v", err)
		}
	}()
}

// EnsureSuperuser creates the first admin account from env vars, so a fresh
// deploy does not have to open the install page.
func EnsureSuperuser(email, password string) {
	if App == nil || email == "" || password == "" {
		return
	}
	// The .env.example placeholder is public; seeding it would hand the
	// dashboard to anyone who can reach the port.
	if password == "change-me" {
		log.Printf("database: PB_ADMIN_PASSWORD is the example placeholder, superuser not created")
		return
	}
	if _, err := App.FindAuthRecordByEmail(core.CollectionNameSuperusers, email); err == nil {
		return
	}
	col, err := App.FindCollectionByNameOrId(core.CollectionNameSuperusers)
	if err != nil {
		log.Printf("database: superuser collection: %v", err)
		return
	}
	rec := core.NewRecord(col)
	rec.SetEmail(email)
	rec.SetPassword(password)
	if err := App.Save(rec); err != nil {
		log.Printf("database: create superuser: %v", err)
		return
	}
	fmt.Printf("[DB] dashboard admin ready for %s\n", email)
}
