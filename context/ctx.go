package context

import (
	"strings"

	"go.mau.fi/whatsmeow"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	waTypes "go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

type Ctx struct {
	client       *whatsmeow.Client
	event        *events.Message
	message      *waE2E.Message
	arguments    []string
	prefix       string
	cmd          string
	info         string // usage guide set by core for the matched command
	audioOnly    bool   // /mp3 style download: convert media to audio before sending
	documentOnly bool   // --doc/-d: send the result as a document
}

func NewCtx(client *whatsmeow.Client, evt *events.Message, prefix, cmd string, args []string) *Ctx {
	return &Ctx{
		client:    client,
		event:     evt,
		message:   Unwrap(evt),
		arguments: args,
		prefix:    prefix,
		cmd:       cmd,
	}
}

func (c *Ctx) Client() *whatsmeow.Client { return c.client }
func (c *Ctx) Event() *events.Message    { return c.event }
func (c *Ctx) Message() *waE2E.Message   { return c.message }
func (c *Ctx) SenderJID() waTypes.JID    { return c.event.Info.Sender.ToNonAD() }
func (c *Ctx) ChatJID() waTypes.JID      { return c.event.Info.Chat }
func (c *Ctx) IsGroup() bool             { return c.event.Info.IsGroup }
func (c *Ctx) IsFromMe() bool            { return c.event.Info.IsFromMe }
func (c *Ctx) Prefix() string {
	if c.prefix == "" {
		return "."
	}
	return c.prefix
}
func (c *Ctx) Cmd() string                { return c.cmd }
func (c *Ctx) Arguments() []string        { return c.arguments }
func (c *Ctx) SetArguments(args []string) { c.arguments = args }

// FullArgs returns all arguments joined by spaces.
func (c *Ctx) FullArgs() string { return c.ArgsFrom(0) }

// SessionIDs returns the chat and sender IDs that key per-user picker sessions.
func (c *Ctx) SessionIDs() (chat, sender string) {
	return c.ChatJID().String(), c.SenderJID().String()
}

// ArgsFrom returns the arguments from index i onward joined by spaces.
func (c *Ctx) ArgsFrom(i int) string {
	if i >= len(c.arguments) {
		return ""
	}
	return strings.Join(c.arguments[i:], " ")
}
func (c *Ctx) SetCommandInfo(guide string) { c.info = guide }
func (c *Ctx) SetAudioOnly(v bool)         { c.audioOnly = v }
func (c *Ctx) AudioOnly() bool             { return c.audioOnly }
func (c *Ctx) SetDocumentOnly(v bool)      { c.documentOnly = v }
func (c *Ctx) DocumentOnly() bool          { return c.documentOnly }
func (c *Ctx) Arg(index int) string {
	if index < len(c.arguments) {
		return c.arguments[index]
	}
	return ""
}

// Usage replies with the matched command's guide, led by the user's problem.
func (c *Ctx) Usage(problem string) {
	c.Reply("⚠️ " + problem + "\n\n" + c.info)
}
