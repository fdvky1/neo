package context

import (
	stdctx "context"
	"strings"

	"go.mau.fi/whatsmeow"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	waTypes "go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// Unwrap returns the inner message of a view-once or ephemeral wrapper,
// or the message itself.
func Unwrap(evt *events.Message) *waE2E.Message {
	if evt == nil {
		return nil
	}
	return UnwrapMessage(evt.Message)
}

// UnwrapMessage peels the wrappers WhatsApp puts around a message: device
// sent, ephemeral, view-once, document-with-caption and edited. whatsmeow has
// usually unwrapped the event already, but a quoted message still carries its
// wrapper, so callers must not assume the first layer is the content.
func UnwrapMessage(m *waE2E.Message) *waE2E.Message {
	for m != nil {
		var inner *waE2E.Message
		switch {
		case m.GetDeviceSentMessage().GetMessage() != nil:
			inner = m.GetDeviceSentMessage().GetMessage()
		case m.GetEphemeralMessage().GetMessage() != nil:
			inner = m.GetEphemeralMessage().GetMessage()
		case m.GetViewOnceMessage().GetMessage() != nil:
			inner = m.GetViewOnceMessage().GetMessage()
		case m.GetViewOnceMessageV2().GetMessage() != nil:
			inner = m.GetViewOnceMessageV2().GetMessage()
		case m.GetViewOnceMessageV2Extension().GetMessage() != nil:
			inner = m.GetViewOnceMessageV2Extension().GetMessage()
		case m.GetDocumentWithCaptionMessage().GetMessage() != nil:
			inner = m.GetDocumentWithCaptionMessage().GetMessage()
		case m.GetEditedMessage().GetMessage() != nil:
			inner = m.GetEditedMessage().GetMessage()
		default:
			return m
		}
		m = inner
	}
	return nil
}

// ParseMessageText extracts text content from a message event.
func ParseMessageText(evt *events.Message) string {
	if evt == nil {
		return ""
	}
	return Text(evt.Message)
}

// GetContextInfo extracts the ContextInfo from any message type.
func GetContextInfo(m *waE2E.Message) *waE2E.ContextInfo {
	m = UnwrapMessage(m)
	switch {
	case m.GetExtendedTextMessage().GetContextInfo() != nil:
		return m.GetExtendedTextMessage().GetContextInfo()
	case m.GetImageMessage().GetContextInfo() != nil:
		return m.GetImageMessage().GetContextInfo()
	case m.GetVideoMessage().GetContextInfo() != nil:
		return m.GetVideoMessage().GetContextInfo()
	case m.GetDocumentMessage().GetContextInfo() != nil:
		return m.GetDocumentMessage().GetContextInfo()
	case m.GetAudioMessage().GetContextInfo() != nil:
		return m.GetAudioMessage().GetContextInfo()
	case m.GetStickerMessage().GetContextInfo() != nil:
		return m.GetStickerMessage().GetContextInfo()
	default:
		return nil
	}
}

// GetQuotedMessage extracts the quoted message from context info.
func GetQuotedMessage(m *waE2E.Message) *waE2E.Message {
	return GetContextInfo(m).GetQuotedMessage()
}

// GetQuotedStanzaID returns the stanza ID of the message being replied to, if any.
func GetQuotedStanzaID(m *waE2E.Message) string {
	return GetContextInfo(m).GetStanzaID()
}

// Text returns the text or caption carried by a message, unwrapping any
// view-once, ephemeral or document wrapper first.
func Text(m *waE2E.Message) string {
	m = UnwrapMessage(m)
	switch {
	case m.GetConversation() != "":
		return m.GetConversation()
	case m.GetExtendedTextMessage().GetText() != "":
		return m.GetExtendedTextMessage().GetText()
	case m.GetImageMessage().GetCaption() != "":
		return m.GetImageMessage().GetCaption()
	case m.GetVideoMessage().GetCaption() != "":
		return m.GetVideoMessage().GetCaption()
	case m.GetDocumentMessage().GetCaption() != "":
		return m.GetDocumentMessage().GetCaption()
	default:
		return ""
	}
}

// WithReply creates ContextInfo that quotes the original message.
func WithReply(evt *events.Message) *waE2E.ContextInfo {
	return &waE2E.ContextInfo{
		StanzaID:      &evt.Info.ID,
		Participant:   proto.String(evt.Info.Sender.String()),
		QuotedMessage: evt.Message,
	}
}

// GetContactName returns a display name for the given JID from the store.
func GetContactName(client *whatsmeow.Client, jid waTypes.JID) string {
	if client == nil || client.Store == nil || client.Store.Contacts == nil {
		return "+" + jid.User
	}
	contact, err := client.Store.Contacts.GetContact(stdctx.Background(), jid)
	if err == nil && contact.Found {
		if contact.PushName != "" {
			return contact.PushName
		}
		if contact.FullName != "" {
			return contact.FullName
		}
		if contact.BusinessName != "" {
			return contact.BusinessName
		}
	}
	return "+" + jid.User
}

// ParseJID parses a JID string, adding @s.whatsapp.net if no server is specified.
func ParseJID(arg string) (waTypes.JID, bool) {
	if arg == "" {
		return waTypes.JID{}, false
	}
	arg = strings.TrimPrefix(arg, "+")
	if !strings.ContainsRune(arg, '@') {
		return waTypes.NewJID(arg, waTypes.DefaultUserServer), arg != ""
	}
	recipient, err := waTypes.ParseJID(arg)
	if err != nil || recipient.User == "" {
		return recipient, false
	}
	return recipient, true
}

// SenderName returns a usable display name for the message sender.
func SenderName(evt *events.Message) string {
	if evt.Info.PushName != "" {
		return evt.Info.PushName
	}
	return "+" + evt.Info.Sender.ToNonAD().User
}

// Identities separates a user's phone-number JID from their LID. In LID chats
// the sender itself is the LID and the alt address is the phone number, so the
// two are swapped into (jid, lid) either way. Empty when unknown.
func Identities(evt *events.Message) (jid, lid string) {
	return SplitIdentities(evt.Info.Sender, evt.Info.SenderAlt)
}

// SplitIdentities is Identities for raw JID pairs, e.g. PushName events.
func SplitIdentities(primary, alt waTypes.JID) (jid, lid string) {
	primary, alt = primary.ToNonAD(), alt.ToNonAD()
	if primary.Server == waTypes.HiddenUserServer {
		return alt.String(), primary.String()
	}
	return primary.String(), alt.String()
}
