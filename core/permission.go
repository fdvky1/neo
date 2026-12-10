package core

import (
	"context"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	waTypes "go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

type Permission string

const (
	PermissionGroupOnly   Permission = "GROUP_ONLY"
	PermissionPrivateOnly Permission = "PRIVATE_ONLY"
	// PermissionGroupAdmin requires the sender to be a group admin. Implies a
	// group chat; combined with PermissionGroupOnly it also rejects DMs.
	PermissionGroupAdmin Permission = "GROUP_ADMIN"
)

// adminLookupTimeout bounds the group-info query that backs the admin check.
const adminLookupTimeout = 8 * time.Second

// CheckCommandPermissions returns an error message if the command's
// permissions deny the event context, or empty string if allowed.
func CheckCommandPermissions(client *whatsmeow.Client, cmd *Command, evt *events.Message) string {
	for _, p := range cmd.Permissions {
		switch p {
		case PermissionGroupOnly:
			if !evt.Info.IsGroup {
				return "Perintah ini hanya bisa dipakai di dalam grup."
			}
		case PermissionPrivateOnly:
			if evt.Info.IsGroup {
				return "Perintah ini hanya bisa dipakai di chat pribadi."
			}
		case PermissionGroupAdmin:
			if !evt.Info.IsGroup {
				return "Perintah ini hanya bisa dipakai di dalam grup."
			}
			if !isGroupAdmin(client, evt) {
				return "Perintah ini hanya bisa dipakai oleh admin grup."
			}
		}
	}
	return ""
}

// isGroupAdmin reports whether the sender is an admin of the event's group.
// A failed lookup denies the command: it is safer to ask an admin to retry
// than to let a non-admin change the group's settings.
func isGroupAdmin(client *whatsmeow.Client, evt *events.Message) bool {
	if client == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), adminLookupTimeout)
	defer cancel()

	info, err := client.GetGroupInfo(ctx, evt.Info.Chat)
	if err != nil || info == nil {
		return false
	}
	sender := evt.Info.Sender.ToNonAD()
	alt := evt.Info.SenderAlt.ToNonAD()
	for _, participant := range info.Participants {
		if !participant.IsAdmin && !participant.IsSuperAdmin {
			continue
		}
		for _, candidate := range []waTypes.JID{participant.JID, participant.PhoneNumber, participant.LID} {
			if candidate.IsEmpty() {
				continue
			}
			if candidate.ToNonAD() == sender || (!alt.IsEmpty() && candidate.ToNonAD() == alt) {
				return true
			}
		}
	}
	return false
}

func permissionText(perms []Permission) string {
	var parts []string
	for _, p := range perms {
		switch p {
		case PermissionGroupOnly:
			parts = append(parts, "grup")
		case PermissionPrivateOnly:
			parts = append(parts, "chat pribadi")
		case PermissionGroupAdmin:
			parts = append(parts, "admin grup")
		}
	}
	return strings.Join(parts, ", ")
}

// sendText sends a plain text reply, so the caller gets feedback instead of silence.
func sendText(client *whatsmeow.Client, evt *events.Message, text string) {
	client.SendMessage(context.Background(), evt.Info.Chat, &waE2E.Message{
		ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text: proto.String(text),
		},
	})
}
