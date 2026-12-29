// Package antirevoke watches incoming messages so it can resend one that a
// member deletes. WhatsApp's revoke protocol message only carries the key of
// the deleted message, so the content has to be remembered when it arrives.
package antirevoke

import (
	"fmt"
	"log"

	hc "neo/context"
	"neo/database"
	"neo/msgcache"

	"go.mau.fi/whatsmeow"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	waTypes "go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// Observe is called for every incoming message event. It remembers message
// content for later lookups and handles revoke protocol messages.
func Observe(client *whatsmeow.Client, evt *events.Message) {
	if client == nil || evt == nil || client.Store == nil || client.Store.EventBuffer == nil {
		return
	}

	if isRevoke(evt.Message) {
		handleRevoke(client, evt)
		return
	}

	// Protocol messages carry no user content worth remembering.
	if evt.Message.GetProtocolMessage() != nil {
		return
	}

	// The bot's own messages are not remembered: a revoke of them is ignored
	// anyway, and storing them would only bloat the session database. Direct
	// chats are skipped too, because /enable antirevoke is group-only and the
	// setting is keyed by group JID. Groups that never enabled it are not
	// stored either: one indexed read beats a write per message, and members
	// of those groups never agreed to have their messages kept.
	if evt.Info.IsFromMe || !evt.Info.IsGroup || !database.AntiRevokeEnabled(evt.Info.Chat.String()) {
		return
	}

	msgcache.Put(client.Store.EventBuffer, evt.Info.Chat, evt.Info.ID, msgcache.Entry{
		Message:   hc.Unwrap(evt),
		Sender:    evt.Info.Sender.ToNonAD(),
		PushName:  evt.Info.PushName,
		Timestamp: evt.Info.Timestamp,
	})
}

// isRevoke reports whether the message is a revoke (delete-for-everyone)
// protocol message.
func isRevoke(m *waE2E.Message) bool {
	protoMsg := m.GetProtocolMessage()
	return protoMsg != nil && protoMsg.GetType() == waE2E.ProtocolMessage_REVOKE
}

func handleRevoke(client *whatsmeow.Client, evt *events.Message) {
	protoMsg := evt.Message.GetProtocolMessage()
	key := protoMsg.GetKey()
	if key == nil {
		return
	}

	// The bot deleting its own message is not something to echo back.
	if evt.Info.IsFromMe || !database.AntiRevokeEnabled(evt.Info.Chat.String()) {
		return
	}

	revokedID := key.GetID()
	if revokedID == "" {
		return
	}

	// A revoke for a message in another chat (delete-for-me synced from the
	// phone) is not a group deletion.
	if remote := key.GetRemoteJID(); remote != "" && !sameChat(remote, evt.Info.Chat) {
		return
	}

	entry, ok := msgcache.Get(client.Store.EventBuffer, evt.Info.Chat, revokedID)
	if !ok {
		// The deleted message was sent before the bot started or has aged out
		// of the cache; nothing to resend.
		return
	}
	msgcache.Delete(client.Store.EventBuffer, evt.Info.Chat, revokedID)

	// Resending media downloads and re-uploads it, which can take a while.
	go resend(client, evt, entry)
}

// sameChat compares a raw remote-JID string with the event's chat JID, ignoring
// any device suffix on the remote side.
func sameChat(remote string, chat waTypes.JID) bool {
	parsed, err := waTypes.ParseJID(remote)
	if err != nil {
		return remote == chat.String()
	}
	return parsed.ToNonAD() == chat.ToNonAD()
}

func resend(client *whatsmeow.Client, evt *events.Message, entry msgcache.Entry) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("antirevoke: panic resending %s: %v", entry.Sender, r)
		}
	}()

	ctx := hc.NewCtx(client, evt, "", "", nil)

	// Name the person who deleted the message; fall back to the author's push
	// name when the revoke carries none (a delete from the sender's own device).
	deleter := evt.Info.PushName
	if deleter == "" {
		deleter = entry.PushName
	}
	if deleter == "" {
		deleter = "+" + entry.Sender.User
	}

	header := fmt.Sprintf("🚫 *Pesan dihapus oleh %s*\n\n", deleter)
	if err := ctx.ResendMessage(entry.Message, header); err != nil {
		log.Printf("antirevoke: resend %s in %s: %v", entry.Sender, evt.Info.Chat, err)
		ctx.Send(fmt.Sprintf("🚫 Pesan %s dihapus, tapi isinya tidak tersimpan.", deleter))
	}
}
