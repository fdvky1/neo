package core

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"neo/antirevoke"
	hc "neo/context"
	"neo/database"
	"neo/greeting"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

type CommandFunc func(ctx *hc.Ctx)

type Command struct {
	Name        string
	Aliases     []string
	Description string
	Category    string
	Usage       string
	Example     string
	Guide       string // extra plain-language notes appended to Detail
	Hidden      bool   // omitted from the help menu / command list
	Permissions []Permission
	Run         CommandFunc
}

// Detail renders the full usage guide for this command.
func (c *Command) Detail(prefix string) string {
	if prefix == "" {
		prefix = "."
	}

	var b strings.Builder
	fmt.Fprintf(&b, "📖 *%s%s*\n%s", prefix, c.Name, c.Description)
	if len(c.Aliases) > 0 {
		fmt.Fprintf(&b, "\n\n*Alias:* %s", strings.Join(c.Aliases, ", "))
	}
	if c.Usage != "" {
		fmt.Fprintf(&b, "\n*Cara pakai:* %s%s", prefix, c.Usage)
	}
	if c.Example != "" {
		fmt.Fprintf(&b, "\n*Contoh:* %s%s", prefix, c.Example)
	}
	if len(c.Permissions) > 0 {
		fmt.Fprintf(&b, "\n*Hanya:* %s", permissionText(c.Permissions))
	}
	if c.Guide != "" {
		fmt.Fprintf(&b, "\n\n%s", c.Guide)
	}
	return b.String()
}

// Default is the global command muxer. Each command registers itself
// via init() — see neo/cmds for the registration pattern.
var Default = New()

type Middleware func(ctx *hc.Ctx) bool

type Handler struct {
	mu          sync.RWMutex
	commands    map[string]*Command
	order       []*Command // registration order, aliases excluded
	prefixes    []string
	middlewares []Middleware
}

func (h *Handler) Use(fn Middleware) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.middlewares = append(h.middlewares, fn)
}

func New(prefixes ...string) *Handler {
	if len(prefixes) == 0 {
		prefixes = []string{"!", "/", "."}
	}
	return &Handler{
		commands: make(map[string]*Command),
		prefixes: prefixes,
	}
}

func (h *Handler) Register(cmds ...*Command) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, cmd := range cmds {
		if cmd.Name == "" {
			panic("core: command name cannot be empty")
		}
		if cmd.Run == nil {
			panic(fmt.Sprintf("core: command %q has no Run function", cmd.Name))
		}
		if _, exists := h.commands[cmd.Name]; !exists {
			h.order = append(h.order, cmd)
		}
		h.commands[cmd.Name] = cmd
		for _, alias := range cmd.Aliases {
			h.commands[alias] = cmd
		}
	}
}

// Get returns the command registered under name or one of its aliases.
func (h *Handler) Get(name string) *Command {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.commands[strings.ToLower(strings.TrimSpace(name))]
}

// GetCommands returns every registered command in registration order, hidden
// ones included (listCommand is skipped by the help menu itself).
func (h *Handler) GetCommands() []*Command {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return append([]*Command(nil), h.order...)
}

func (h *Handler) EventHandler(client *whatsmeow.Client) func(any) {
	return func(rawEvt any) {
		switch evt := rawEvt.(type) {
		case *events.Message:
			go h.processMessage(client, evt)
		case *events.PushName:
			jid, lid := hc.SplitIdentities(evt.JID, evt.JIDAlt)
			go database.UpdatePushName(jid, lid, evt.NewPushName)
		case *events.GroupInfo:
			if evt.Name != nil {
				go database.TrackGroup(evt.JID.String(), "", evt.Name.Name)
			}
			go greeting.Handle(client, evt)
		case *events.JoinedGroup:
			go database.TrackGroup(evt.JID.String(), "", evt.Name)
		case *events.Connected:
			// Group names are only in events when they change or when we join,
			// so pull the existing ones once per connection.
			go syncGroups(client)
		}
	}
}

func (h *Handler) processMessage(client *whatsmeow.Client, evt *events.Message) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Printf("[CMD] panic from %s: %v\n", formatSenderInfo(evt), r)
		}
	}()

	// Remember message content before command dispatch, so a later revoke can
	// find the original.
	antirevoke.Observe(client, evt)

	text := hc.ParseMessageText(evt)
	prefix, cmd, args, isCmd := parseCommand(text, h.prefixes)
	ctx := hc.NewCtx(client, evt, prefix, cmd, args)

	h.mu.RLock()
	middlewares := append([]Middleware(nil), h.middlewares...)
	h.mu.RUnlock()
	for _, middleware := range middlewares {
		if middleware(ctx) {
			return
		}
	}

	if !isCmd {
		return
	}

	command := h.Get(cmd)
	// Only answer (and record) something that reads like a command, so ordinary
	// text such as ".5 menit lagi" does not get a reply or a Users row.
	if command == nil && !looksLikeCommand(cmd) {
		return
	}

	// Every sender who reaches a command is remembered, in groups and DMs.
	jid, lid := hc.Identities(evt)
	pushName := evt.Info.PushName
	var groupJID string
	if evt.Info.IsGroup {
		groupJID = evt.Info.Chat.String()
	}
	go func() {
		database.TrackUser(jid, lid, pushName)
		if groupJID != "" {
			database.TrackGroup(groupJID, "", "")
		}
	}()

	// Unknown words are ignored, so ordinary text never gets a "not found"
	// reply. Only registered commands have a Run to call.
	if command == nil {
		return
	}
	ctx.SetCommandInfo(command.Detail(prefix))

	if msg := CheckCommandPermissions(client, command, evt); msg != "" {
		ctx.Send(msg)
		return
	}

	fmt.Printf("[CMD] %s > %s%s\n", formatSenderInfo(evt), prefix, cmd)
	command.Run(ctx)
}

func parseCommand(text string, prefixes []string) (prefix, cmd string, args []string, ok bool) {
	// Mobile keyboards insert leading spaces and invisible characters (e.g.
	// zero-width space) that would otherwise hide the prefix or corrupt the
	// command name.
	text = strings.TrimLeftFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || isInvisible(r)
	})
	if text == "" {
		return
	}
	if strings.HasPrefix(text, "$ ") {
		return "$", "exec", strings.Fields(text[2:]), true
	}
	for _, p := range prefixes {
		if strings.HasPrefix(text, p) {
			rest := stripInvisible(text[len(p):])
			parts := strings.Fields(rest)
			if len(parts) == 0 {
				return
			}
			return p, strings.ToLower(parts[0]), parts[1:], true
		}
	}
	return
}

// isInvisible reports runes that are not whitespace but render as nothing,
// such as the zero-width space and BOM mobile keyboards can insert.
func isInvisible(r rune) bool {
	return r == '\u200b' || r == '\u200c' || r == '\u200d' || r == '\ufeff'
}

// stripInvisible removes invisible runes from s.
func stripInvisible(s string) string {
	return strings.Map(func(r rune) rune {
		if isInvisible(r) {
			return -1
		}
		return r
	}, s)
}

// IsCommand reports whether text starts with a command prefix followed by a word.
func (h *Handler) IsCommand(text string) bool {
	_, _, _, ok := parseCommand(text, h.prefixes)
	return ok
}

// looksLikeCommand filters out punctuation ("..") and numeric shorthand
// (".5 menit") so only a word-shaped prefix token is treated as a command.
func looksLikeCommand(name string) bool {
	if utf8.RuneCountInString(name) < 2 {
		return false
	}
	hasLetter := false
	for _, r := range name {
		if unicode.IsLetter(r) {
			hasLetter = true
		}
	}
	return hasLetter
}

// syncGroups stores every group the bot is in, names included.
func syncGroups(client *whatsmeow.Client) {
	groups, err := client.GetJoinedGroups(context.Background())
	if err != nil {
		fmt.Printf("[GROUP] failed to load joined groups: %v\n", err)
		return
	}
	for _, g := range groups {
		database.TrackGroup(g.JID.String(), "", g.Name)
		if slices.ContainsFunc(g.Participants, func(p types.GroupParticipant) bool { return p.JID.IsBot() }) {
			// GetJoinedGroups caches Meta AI (@bot) as a member; sends then fan out
			// to it and WhatsApp drops them for everyone. GetGroupInfo recaches
			// the list without the bot.
			// shortcut: a later GroupInfo event can re-add it; drop when whatsmeow filters bots itself.
			if _, err := client.GetGroupInfo(context.Background(), g.JID); err != nil {
				fmt.Printf("[GROUP] failed to refresh %s: %v\n", g.JID, err)
			}
		}
	}
}

func formatSenderInfo(evt *events.Message) string {
	sender := evt.Info.Sender.ToNonAD().String()
	if evt.Info.IsGroup {
		return fmt.Sprintf("[%s] %s", evt.Info.Chat.String(), sender)
	}
	return sender
}
