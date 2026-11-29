// Package web adds a "Bot" page to PocketBase's admin UI: connection state,
// pairing QR, and the bot's own profile (name, status text, photo).
package web

import (
	"context"
	"embed"
	"encoding/json/v2"
	"io"
	"io/fs"
	"net/http"
	"strings"

	"neo/bot"
	"neo/broadcast"
	"neo/database"
	"neo/helper"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/routine"
	"github.com/pocketbase/pocketbase/tools/subscriptions"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/types"
)

//go:embed ui
var uiFS embed.FS

// Realtime topics the page listens on.
const (
	topic          = "bot/state"
	broadcastTopic = "bot/broadcast"
)

var (
	b      *bot.Bot
	appRef core.App

	broadcastCtx    context.Context
	cancelBroadcast context.CancelFunc
)

// Register wires the admin UI extension, its API and the realtime push into
// the PocketBase app. Call it before database.ServeDashboard.
func Register(app *core.BaseApp, botInstance *bot.Bot) {
	b = botInstance
	appRef = app

	app.OnRealtimeSubscribeRequest().BindFunc(func(e *core.RealtimeSubscribeRequestEvent) error {
		// Guests have no Collection(); only the dashboard uses this topic.
		if e.Auth == nil || !e.Auth.IsSuperuser() {
			e.Subscriptions = filterOutTopics(e.Subscriptions, topic, broadcastTopic)
		}
		if err := e.Next(); err != nil {
			return err
		}
		// Push the current state right away so the page renders without a fetch.
		if e.Client.HasSubscription(topic) {
			if data, err := json.Marshal(b.State()); err == nil {
				e.Client.Send(subscriptions.Message{Name: topic, Data: data})
			}
		}
		return nil
	})

	// A broadcast goroutine may still be running when the process stops; cancel
	// it so its gaps do not hold shutdown open.
	broadcastCtx, cancelBroadcast = context.WithCancel(context.Background())
	app.OnTerminate().BindFunc(func(e *core.TerminateEvent) error {
		cancelBroadcast()
		return e.Next()
	})

	b.OnChange(func() {
		data, err := json.Marshal(b.State())
		if err != nil {
			return
		}
		// Send blocks on the client's unbuffered channel, so never do it inline:
		// a stalled SSE connection would otherwise freeze the bot's state updates.
		for _, client := range appRef.SubscriptionsBroker().Clients() {
			if client.HasSubscription(topic) {
				routine.FireAndForget(func() { client.Send(subscriptions.Message{Name: topic, Data: data}) })
			}
		}
	})

	app.OnServe().BindFunc(func(e *core.ServeEvent) error {
		sub, err := fs.Sub(uiFS, "ui")
		if err != nil {
			return err
		}
		// The dashboard loads every registered extension's main.js from here.
		e.UIExtensions = append(e.UIExtensions, core.UIExtension{Name: "bot", FS: sub})

		api := e.Router.Group("/api/bot").Bind(apis.RequireSuperuserAuth())
		api.POST("/start", start)
		api.POST("/stop", stop)
		api.POST("/logout", logout)
		api.POST("/name", setName)
		api.POST("/about", setAbout)
		api.POST("/photo", setPhoto)
		api.GET("/broadcast", broadcastPreview)
		api.POST("/broadcast", sendBroadcast)
		return e.Next()
	})
}

func filterOutTopics(subs []string, topics ...string) []string {
	kept := make([]string, 0, len(subs))
	for _, s := range subs {
		allowed := true
		for _, t := range topics {
			if strings.HasPrefix(s, t) {
				allowed = false
				break
			}
		}
		if allowed {
			kept = append(kept, s)
		}
	}
	return kept
}

func start(e *core.RequestEvent) error {
	if err := b.Start(); err != nil {
		return e.BadRequestError("start: "+err.Error(), nil)
	}
	return e.JSON(http.StatusOK, b.State())
}

func stop(e *core.RequestEvent) error {
	b.Stop()
	return e.JSON(http.StatusOK, b.State())
}

func logout(e *core.RequestEvent) error {
	if err := b.Logout(e.Request.Context()); err != nil {
		return e.BadRequestError("logout: "+err.Error(), nil)
	}
	return e.JSON(http.StatusOK, b.State())
}

func setName(e *core.RequestEvent) error {
	if err := requireLogin(e); err != nil {
		return err
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := e.BindBody(&body); err != nil {
		return e.BadRequestError(err.Error(), nil)
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		return e.BadRequestError("name is required", nil)
	}
	ctx := e.Request.Context()
	// the sync reply updates Store.PushName and persists it
	if err := b.Client().SendAppState(ctx, appstate.BuildSettingPushName(name)); err != nil {
		return e.BadRequestError("set name: "+err.Error(), nil)
	}
	// The server only learns the new name from a presence update.
	if err := b.Client().SendPresence(ctx, types.PresenceAvailable); err != nil {
		return e.BadRequestError("send presence: "+err.Error(), nil)
	}
	b.Emit()
	return e.JSON(http.StatusOK, b.State())
}

func setAbout(e *core.RequestEvent) error {
	if err := requireLogin(e); err != nil {
		return err
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := e.BindBody(&body); err != nil {
		return e.BadRequestError(err.Error(), nil)
	}
	text := strings.TrimSpace(body.Text)
	if err := b.Client().SetStatusMessage(e.Request.Context(), types.SetStatusInput{Text: &text}); err != nil {
		return e.BadRequestError("set status: "+err.Error(), nil)
	}
	return e.JSON(http.StatusOK, b.State())
}

func setPhoto(e *core.RequestEvent) error {
	if err := requireLogin(e); err != nil {
		return err
	}
	files, err := e.FindUploadedFiles("photo")
	if err != nil || len(files) == 0 {
		return e.BadRequestError("photo file is required", nil)
	}
	f, err := files[0].Reader.Open()
	if err != nil {
		return e.InternalServerError("open upload", err)
	}
	defer f.Close()
	raw, err := io.ReadAll(f)
	if err != nil {
		return e.InternalServerError("read upload", err)
	}
	jpeg, err := helper.ConvertToProfileJpeg(raw)
	if err != nil {
		return e.BadRequestError(err.Error(), nil)
	}

	// An empty JID makes whatsmeow omit the target attribute, which is what the
	// account's own photo needs. With a target (our own JID) the server never
	// answers and the IQ hangs until its 75s timeout.
	//
	// shortcut: the request is still open-ended; if the server ever stops
	// answering, give this IQ a shorter Timeout instead of waiting 75s.
	if _, err := b.Client().SetGroupPhoto(e.Request.Context(), types.EmptyJID, jpeg); err != nil {
		return e.BadRequestError("set photo: "+err.Error(), nil)
	}
	return e.JSON(http.StatusOK, b.State())
}

type broadcastPreviewResponse struct {
	Text      string `json:"text"`
	GroupOnly bool   `json:"groupOnly"`
	Groups    int    `json:"groups"`
	Users     int    `json:"users"`
}

func broadcastPreview(e *core.RequestEvent) error {
	saved := database.LoadBroadcast()
	groups, users := broadcast.Counts()
	return e.JSON(http.StatusOK, broadcastPreviewResponse{
		Text:      saved.Text,
		GroupOnly: saved.GroupOnly,
		Groups:    groups,
		Users:     users,
	})
}

func sendBroadcast(e *core.RequestEvent) error {
	if err := requireLogin(e); err != nil {
		return err
	}
	var body struct {
		Text      string `json:"text"`
		GroupOnly bool   `json:"groupOnly"`
	}
	if err := e.BindBody(&body); err != nil {
		return e.BadRequestError(err.Error(), nil)
	}
	text := strings.TrimSpace(body.Text)
	if text == "" {
		return e.BadRequestError("message is required", nil)
	}
	if !broadcast.TryLock() {
		return e.BadRequestError("another broadcast is running", nil)
	}

	database.SaveBroadcast(database.BroadcastSettings{Text: text, GroupOnly: body.GroupOnly})

	// Sending to a long list can outlast the server's 5 minute write timeout,
	// so run it in the background and stream progress over realtime. The HTTP
	// answer only confirms the start.
	client := b.Client()
	opts := broadcast.Options{GroupOnly: body.GroupOnly}
	go func() {
		defer broadcast.Unlock()
		res := broadcast.Send(broadcastCtx, client, text, opts, pushBroadcast)
		pushBroadcast(res) // final snapshot, in case the last report was missed
	}()
	return e.JSON(http.StatusAccepted, map[string]bool{"started": true})
}

func pushBroadcast(res broadcast.Result) {
	data, err := json.Marshal(res)
	if err != nil {
		return
	}
	for _, client := range appRef.SubscriptionsBroker().Clients() {
		if client.HasSubscription(broadcastTopic) {
			routine.FireAndForget(func() {
				client.Send(subscriptions.Message{Name: broadcastTopic, Data: data})
			})
		}
	}
}

func requireLogin(e *core.RequestEvent) error {
	c := b.Client()
	if c == nil || !c.IsConnected() || !c.IsLoggedIn() {
		return e.BadRequestError("bot is not logged in to WhatsApp", nil)
	}
	return nil
}
