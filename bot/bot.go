// Package bot owns the WhatsApp client lifecycle: start, stop and logout.
// The web package drives it from the dashboard and reads its state.
package bot

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"sync"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"rsc.io/qr"
)

// State is the snapshot the dashboard renders. Phase is the source of truth for
// the Start/Stop buttons; the booleans are what whatsmeow reports right now.
type State struct {
	Phase    string `json:"phase"`    // stopped | starting | pairing | online
	Running  bool   `json:"running"`  // socket open
	LoggedIn bool   `json:"loggedIn"` // authenticated (see IsLoggedIn quirk)
	JID      string `json:"jid"`
	PushName string `json:"pushName"`
	QR       string `json:"qr"` // PNG data URL while pairing, empty otherwise
}

// Phases of the bot lifecycle.
const (
	PhaseStopped  = "stopped"
	PhaseStarting = "starting" // Start accepted, not connected yet
	PhasePairing  = "pairing"  // connected, waiting for the QR scan
	PhaseOnline   = "online"   // authenticated to WhatsApp
)

// Bot owns one WhatsApp client at a time. Once logged out the client is
// dropped, so the next Start pairs a brand-new device.
type Bot struct {
	mu        sync.Mutex
	container *sqlstore.Container
	client    *whatsmeow.Client
	onEvent   func(*whatsmeow.Client) func(any)
	onChange  func()
	onIntent  func(running bool)
	phase     string
	qr        string
	cancelQR  context.CancelFunc
	ready     chan struct{} // closed when Start finishes; nil when idle
}

// New wraps the session store. onEvent must return the event handler for a
// client, usually core.Default.EventHandler.
func New(container *sqlstore.Container, onEvent func(*whatsmeow.Client) func(any)) *Bot {
	return &Bot{container: container, onEvent: onEvent, phase: PhaseStopped}
}

// OnChange registers the callback invoked whenever the state may have changed.
// It runs without any Bot lock held.
func (b *Bot) OnChange(fn func()) {
	b.mu.Lock()
	b.onChange = fn
	b.mu.Unlock()
}

// OnIntent registers the callback that persists the start/stop intent, so a
// restart can restore it. Called on the caller's goroutine.
func (b *Bot) OnIntent(fn func(running bool)) {
	b.mu.Lock()
	b.onIntent = fn
	b.mu.Unlock()
}

func (b *Bot) setIntent(running bool) {
	b.mu.Lock()
	fn := b.onIntent
	b.mu.Unlock()
	if fn != nil {
		fn(running)
	}
}

// Start connects the client, pairing a new device if no session exists. It is
// synchronous up to Connect() so a caller can report success or failure, and
// calling it twice is a no-op, including while a previous call is in flight.
func (b *Bot) Start() error {
	b.mu.Lock()
	if b.ready != nil {
		// a Start is already running; wait for it instead of racing it
		wait := b.ready
		b.mu.Unlock()
		<-wait
		return nil
	}
	if b.phase == PhaseOnline || b.phase == PhasePairing || b.phase == PhaseStarting {
		b.mu.Unlock()
		return nil
	}
	ready := make(chan struct{})
	b.ready = ready
	b.phase = PhaseStarting
	b.mu.Unlock()

	defer func() {
		b.mu.Lock()
		b.ready = nil
		b.mu.Unlock()
		close(ready)
	}()

	err := b.connectLocked()
	if err != nil {
		b.mu.Lock()
		b.phase = PhaseStopped
		b.mu.Unlock()
		b.emit()
		return err
	}
	b.setIntent(true)
	b.emit()
	return nil
}

// connectLocked runs the connection sequence. Callers hold no lock.
func (b *Bot) connectLocked() error {
	b.mu.Lock()
	c := b.client
	b.mu.Unlock()

	if c == nil {
		device, err := b.container.GetFirstDevice(context.Background())
		if err != nil {
			return fmt.Errorf("get device: %w", err)
		}
		c = whatsmeow.NewClient(device, waLog.Stdout("Client", "DEBUG", true))
		c.ManualHistorySyncDownload = false
		c.DisableManualHistorySyncReceipt = true
		c.AddEventHandler(b.onEvent(c))
		c.AddEventHandler(b.watch)

		b.mu.Lock()
		b.client = c
		b.mu.Unlock()
	}

	if c.Store.ID == nil {
		ctx, cancel := context.WithCancel(context.Background())
		ch, err := c.GetQRChannel(ctx)
		if err != nil {
			cancel()
			return fmt.Errorf("qr channel: %w", err)
		}
		b.mu.Lock()
		b.cancelQR = cancel
		b.phase = PhasePairing
		b.mu.Unlock()
		go b.consumeQR(ch)
	}

	if err := c.Connect(); err != nil {
		b.dropClient(c)
		return fmt.Errorf("connect: %w", err)
	}
	return nil
}

// dropClient discards c if it is still the current client, so the next Start
// builds a fresh client with its own QR channel.
func (b *Bot) dropClient(c *whatsmeow.Client) {
	b.mu.Lock()
	if b.client != c {
		b.mu.Unlock()
		return
	}
	cancel := b.cancelQR
	b.resetLocked()
	b.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if c.IsConnected() {
		c.Disconnect()
	}
}

// resetLocked forgets the client and pairing state. Caller holds b.mu.
func (b *Bot) resetLocked() {
	b.client = nil
	b.cancelQR = nil
	b.qr = ""
	b.phase = PhaseStopped
}

// Resume reconnects on boot only when the bot was running before the restart.
// A bot stopped on purpose or never started stays down.
func (b *Bot) Resume(running bool) error {
	if !running {
		return nil
	}
	return b.Start()
}

// Stop disconnects but keeps the session, so Start reconnects without a QR.
// It records the stopped intent, so the bot stays down after a restart.
func (b *Bot) Stop() {
	b.stop(true)
}

// Shutdown disconnects for process exit without changing the saved intent, so
// a bot that was running resumes on the next boot.
func (b *Bot) Shutdown() {
	b.stop(false)
}

func (b *Bot) stop(clearIntent bool) {
	b.mu.Lock()
	c, cancel := b.client, b.cancelQR
	b.cancelQR = nil
	b.qr = ""
	b.phase = PhaseStopped
	b.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	// Disconnect does not reset whatsmeow's IsLoggedIn flag; our phase is what
	// the UI reads, so the stale flag no longer matters. Discard the client so a
	// later Start cannot inherit a half-closed socket.
	if c != nil {
		c.Disconnect()
		b.mu.Lock()
		if b.client == c {
			b.client = nil
		}
		b.mu.Unlock()
	}
	if clearIntent {
		b.setIntent(false)
	}
	b.emit()
}

// Logout unlinks the device from WhatsApp and drops the local session.
func (b *Bot) Logout(ctx context.Context) error {
	b.mu.Lock()
	c := b.client
	b.mu.Unlock()
	if c == nil || !c.IsConnected() || !c.IsLoggedIn() {
		return errors.New("bot is not logged in to WhatsApp")
	}
	if err := c.Logout(ctx); err != nil {
		return err
	}
	b.mu.Lock()
	b.resetLocked()
	b.mu.Unlock()
	// After a logout the bot stays stopped until started again; this also
	// clears the intent so a restart does not try to revive the dead session.
	b.setIntent(false)
	b.emit()
	return nil
}

// Client returns the current client, nil when none was started or after logout.
func (b *Bot) Client() *whatsmeow.Client {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.client
}

// State snapshots the client for the dashboard.
func (b *Bot) State() State {
	b.mu.Lock()
	defer b.mu.Unlock()

	s := State{Phase: b.phase, QR: b.qr}
	if b.client == nil {
		return s
	}
	s.Running = b.client.IsConnected()
	// IsLoggedIn only turns false on a stream error, not on Disconnect.
	s.LoggedIn = s.Running && b.client.IsLoggedIn()
	if s.LoggedIn {
		// Reconcile here too: a resumed session may answer queries before the
		// Connected event reaches watch(), and the UI must not lag behind.
		s.Phase = PhaseOnline
		b.phase = PhaseOnline
	} else if s.Running && s.Phase == "" {
		s.Phase = PhasePairing
		b.phase = PhasePairing
	}
	if id := b.client.Store.GetJID(); !id.IsEmpty() {
		s.JID = id.ToNonAD().String()
	}
	s.PushName = b.client.Store.PushName
	return s
}

func (b *Bot) consumeQR(ch <-chan whatsmeow.QRChannelItem) {
	for evt := range ch {
		b.mu.Lock()
		if evt.Event == whatsmeow.QRChannelEventCode {
			b.qr = encodeQR(evt.Code)
		} else {
			b.qr = ""
			log.Printf("bot: login event: %s", evt.Event)
		}
		b.mu.Unlock()
		b.emit()
	}
}

// watch re-emits when the connection state changes on its own, e.g. after an
// automatic reconnect or a logout triggered from the phone.
func (b *Bot) watch(rawEvt any) {
	// A successful pairing flips the phase before the first QR-consuming event
	// can fire again; Connected also arrives after an automatic reconnect.
	if e, ok := rawEvt.(*events.Connected); ok && e != nil {
		b.mu.Lock()
		if b.phase == PhasePairing || b.phase == PhaseStarting {
			b.phase = PhaseOnline
		}
		b.mu.Unlock()
	}
	// whatsmeow deletes the device store itself when the phone unlinks us, so
	// drop our client too or the next Start would reuse a dead session.
	if _, ok := rawEvt.(*events.LoggedOut); ok {
		b.mu.Lock()
		b.resetLocked()
		b.mu.Unlock()
		b.setIntent(false)
	}
	switch rawEvt.(type) {
	case *events.Connected, *events.Disconnected, *events.LoggedOut, *events.StreamReplaced:
		b.emit()
	}
}

// Emit pushes the current state to subscribers, for changes made inside the
// bot itself (e.g. a new push name).
func (b *Bot) Emit() { b.emit() }

func (b *Bot) emit() {
	b.mu.Lock()
	fn := b.onChange
	b.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// encodeQR renders a pairing code as a PNG data URL.
func encodeQR(code string) string {
	c, err := qr.Encode(code, qr.L)
	if err != nil {
		log.Printf("bot: encode qr: %v", err)
		return ""
	}
	c.Scale = 8
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(c.PNG())
}
