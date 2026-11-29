package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"neo/bot"
	_ "neo/cmds"
	"neo/cmds/group"
	"neo/core"
	"neo/database"
	"neo/web"

	"github.com/davidbyttow/govips/v2/vips"
	"github.com/joho/godotenv"
	_ "github.com/mattn/go-sqlite3"
	"go.mau.fi/whatsmeow/proto/waCompanionReg"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

func init() {
	godotenv.Load()

	store.SetOSInfo("macOS", [3]uint32{10, 15, 7})
	store.DeviceProps.PlatformType = waCompanionReg.DeviceProps_SAFARI.Enum()
	store.DeviceProps.HistorySyncConfig.InlineInitialPayloadInE2EeMsg = proto.Bool(false)
	store.DeviceProps.HistorySyncConfig.RecentSyncDaysLimit = nil
	store.DeviceProps.HistorySyncConfig.FullSyncDaysLimit = nil
	store.DeviceProps.HistorySyncConfig.FullSyncSizeMbLimit = nil
}

func main() {
	vips.Startup(nil)
	defer vips.Shutdown()

	// Synchronous: filters are read from memory by a middleware that can run
	// as soon as the first message arrives, so the cache must be warm first.
	database.Init(os.Getenv("PB_DATA_DIR"))
	database.EnsureSuperuser(os.Getenv("PB_ADMIN_EMAIL"), os.Getenv("PB_ADMIN_PASSWORD"))
	group.LoadCache()

	dbLog := waLog.Stdout("Database", "DEBUG", true)
	ctx := context.Background()
	container, err := sqlstore.New(ctx, "sqlite3", fmt.Sprintf("file:%s?_foreign_keys=on", os.Getenv("SESSION_PATH")), dbLog)
	if err != nil {
		panic(err)
	}

	whatsapp := bot.New(container, core.Default.EventHandler)
	whatsapp.OnIntent(database.SaveRunning)

	// The management page shares the dashboard server, so register before it
	// starts listening. An unpaired session waits for the Start button instead
	// of printing a QR at boot.
	web.Register(database.App, whatsapp)
	database.ServeDashboard(os.Getenv("PB_HTTP_ADDR"))

	// Restore the start/stop intent saved before the restart.
	if err := whatsapp.Resume(database.LoadRunning()); err != nil {
		panic(err)
	}

	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
	<-c

	whatsapp.Shutdown()
}
