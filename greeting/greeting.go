package greeting

import (
	"context"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"neo/database"

	"go.mau.fi/whatsmeow"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	waTypes "go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// Default texts, used until a group overrides them with /set.
const (
	DefaultWelcomeText = "Halo @%number%, selamat datang di *%subject%*! 👋"
	DefaultLeaveText   = "Selamat jalan @%number% 👋"
)

const (
	// avatarTimeout bounds profile-picture lookups so a slow server cannot
	// stall the event handler.
	avatarTimeout = 8 * time.Second
	// maxAvatarBytes caps a downloaded picture; WhatsApp pictures are small,
	// so anything larger is a misbehaving server.
	maxAvatarBytes = 5 << 20
	// maxCaption keeps the text within WhatsApp's image caption limit.
	maxCaption = 1000
)

var httpClient = &http.Client{Timeout: avatarTimeout}

// sem bounds how many greetings are processed at once. A burst of joins must
// not turn into a burst of uploads, which is what gets a number rate limited.
var sem = make(chan struct{}, 2)

// Handle is the event entry point. Callers run it in its own goroutine.
func Handle(client *whatsmeow.Client, evt *events.GroupInfo) {
	if client == nil || evt == nil {
		return
	}
	if len(evt.Join) == 0 && len(evt.Leave) == 0 {
		return
	}
	sem <- struct{}{}
	defer func() { <-sem }()
	handleGroupInfo(client, evt)
}

// handleGroupInfo sends a card for every participant who joined or left, if
// that greeting is enabled for the group.
func handleGroupInfo(client *whatsmeow.Client, evt *events.GroupInfo) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("greeting: panic for %s: %v", evt.JID, r)
		}
	}()

	cfg := database.LoadGreeting(evt.JID.String())
	if !cfg.Welcome && !cfg.Leave {
		return
	}

	// The live group info gives the current name (%subject%) and participant
	// count; the event and the stored row are fallbacks.
	groupName, memberCount := groupDetails(client, evt)
	ownIDs := ownIdentities(client)

	if cfg.Welcome {
		for _, jid := range evt.Join {
			if isSelf(jid, ownIDs) {
				continue // the bot joining is not a member to welcome
			}
			sendCard(client, evt.JID, jid, KindWelcome, cfg.WelcomeText, groupName, memberCount)
		}
	}
	if cfg.Leave {
		for _, jid := range evt.Leave {
			if isSelf(jid, ownIDs) {
				continue
			}
			sendCard(client, evt.JID, jid, KindLeave, cfg.LeaveText, groupName, memberCount)
		}
	}
}

// groupDetails returns the group name and participant count.
func groupDetails(client *whatsmeow.Client, evt *events.GroupInfo) (string, int) {
	name := ""
	if evt.Name != nil {
		name = evt.Name.Name
	}
	count := 0

	ctx, cancel := context.WithTimeout(context.Background(), avatarTimeout)
	defer cancel()
	if info, err := client.GetGroupInfo(ctx, evt.JID); err == nil && info != nil {
		if info.Name != "" {
			name = info.Name
		}
		count = len(info.Participants)
	}
	if name == "" {
		name = database.LoadGroupName(evt.JID.String())
	}
	return name, count
}

// sendCard renders and sends one welcome or leave card. Any failure falls back
// to a plain text message, so the event is never silently dropped.
func sendCard(client *whatsmeow.Client, groupJID, participant waTypes.JID, kind, rawText, groupName string, memberCount int) {
	participant = participant.ToNonAD()
	number, mentionJID := resolveParticipant(client, participant)

	text := expand(rawText, number, groupName, kind)
	if len([]rune(text)) > maxCaption {
		text = string([]rune(text)[:maxCaption])
	}

	card, err := Render(RenderOptions{
		Kind:        kind,
		UserName:    number,
		GroupName:   groupName,
		MemberCount: memberCount,
		Avatar:      profilePicture(client, participant),
		GroupIcon:   profilePicture(client, groupJID),
	})
	if err != nil {
		log.Printf("greeting: render %s for %s: %v", kind, participant, err)
		sendText(client, groupJID, text)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	resp, err := client.Upload(ctx, card, whatsmeow.MediaImage)
	if err != nil {
		log.Printf("greeting: upload %s for %s: %v", kind, participant, err)
		sendText(client, groupJID, text)
		return
	}

	msg := &waE2E.Message{
		ImageMessage: &waE2E.ImageMessage{
			Caption:       proto.String(text),
			Mimetype:      proto.String("image/jpeg"),
			URL:           &resp.URL,
			DirectPath:    &resp.DirectPath,
			MediaKey:      resp.MediaKey,
			FileEncSHA256: resp.FileEncSHA256,
			FileSHA256:    resp.FileSHA256,
			FileLength:    &resp.FileLength,
			Width:         proto.Uint32(CanvasWidth),
			Height:        proto.Uint32(CanvasHeight),
			ContextInfo: &waE2E.ContextInfo{
				MentionedJID: []string{mentionJID.String()},
			},
		},
	}
	if _, err := client.SendMessage(context.Background(), groupJID, msg); err != nil {
		log.Printf("greeting: send %s for %s: %v", kind, participant, err)
	}
}

// resolveParticipant returns the digits shown on the card and the JID to
// mention. LID participants are mapped back to their phone number when the
// store knows it; otherwise the LID itself is mentioned, which works in LID
// groups.
func resolveParticipant(client *whatsmeow.Client, participant waTypes.JID) (string, waTypes.JID) {
	if participant.Server == waTypes.HiddenUserServer && client.Store != nil && client.Store.LIDs != nil {
		ctx, cancel := context.WithTimeout(context.Background(), avatarTimeout)
		defer cancel()
		if pn, err := client.Store.LIDs.GetPNForLID(ctx, participant); err == nil && !pn.IsEmpty() {
			return pn.User, pn.ToNonAD()
		}
	}
	return participant.User, participant
}

// expand fills the placeholders. @%number% becomes a WhatsApp mention; the
// ContextInfo in the outgoing message points at the same JID.
func expand(raw, number, groupName, kind string) string {
	if strings.TrimSpace(raw) == "" {
		if kind == KindLeave {
			raw = DefaultLeaveText
		} else {
			raw = DefaultWelcomeText
		}
	}
	return strings.NewReplacer(
		"@%number%", "@"+number,
		"%number%", number,
		"%user%", number,
		"%subject%", groupName,
	).Replace(raw)
}

// profilePicture downloads a profile picture, returning nil when there is none
// or the lookup fails; the renderer then uses its placeholder.
func profilePicture(client *whatsmeow.Client, jid waTypes.JID) []byte {
	if jid.IsEmpty() {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), avatarTimeout)
	defer cancel()

	pic, err := client.GetProfilePictureInfo(ctx, jid, &whatsmeow.GetProfilePictureParams{})
	if err != nil || pic == nil || pic.URL == "" {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pic.URL, nil)
	if err != nil {
		return nil
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAvatarBytes))
	if err != nil {
		return nil
	}
	return data
}

func sendText(client *whatsmeow.Client, group waTypes.JID, text string) {
	_, err := client.SendMessage(context.Background(), group, &waE2E.Message{
		ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text)},
	})
	if err != nil {
		log.Printf("greeting: send text to %s: %v", group, err)
	}
}

// ownIdentities returns the bot's own JID and LID so it can skip greeting
// itself. A LID-addressed participant would otherwise not match the phone
// number JID alone.
func ownIdentities(client *whatsmeow.Client) []waTypes.JID {
	if client.Store == nil {
		return nil
	}
	var ids []waTypes.JID
	if client.Store.ID != nil {
		ids = append(ids, client.Store.ID.ToNonAD())
	}
	if !client.Store.LID.IsEmpty() {
		ids = append(ids, client.Store.LID.ToNonAD())
	}
	return ids
}

func isSelf(jid waTypes.JID, own []waTypes.JID) bool {
	jid = jid.ToNonAD()
	for _, id := range own {
		if jid == id {
			return true
		}
	}
	return false
}
