package context

import (
	stdctx "context"
	"encoding/json"

	"github.com/google/uuid"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waAICommon"
	"go.mau.fi/whatsmeow/proto/waAICommonDeprecated"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	waTypes "go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

func (c *Ctx) sendText(text string, contextInfo *waE2E.ContextInfo) {
	msg := &waE2E.Message{
		ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text:        proto.String(text),
			ContextInfo: contextInfo,
		},
	}
	c.client.SendMessage(stdctx.Background(), c.event.Info.Chat, msg)
}

func (c *Ctx) Reply(text string) { c.sendText(text, WithReply(c.event)) }

func (c *Ctx) Send(text string) { c.sendText(text, nil) }

func (c *Ctx) SendMessage(msg *waE2E.Message, extra ...whatsmeow.SendRequestExtra) {
	c.client.SendMessage(stdctx.Background(), c.event.Info.Chat, msg, extra...)
}

// SendMessageID sends msg and returns the message ID assigned by WhatsApp.
func (c *Ctx) SendMessageID(msg *waE2E.Message) (string, error) {
	resp, err := c.client.SendMessage(stdctx.Background(), c.event.Info.Chat, msg)
	return resp.ID, err
}

// SendTextID sends a text message and returns its WhatsApp message ID.
func (c *Ctx) SendTextID(text string) (string, error) {
	return c.SendMessageID(&waE2E.Message{
		ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text)},
	})
}

// EditMessage replaces the content of one of the bot's own messages.
func (c *Ctx) EditMessage(id string, content *waE2E.Message) error {
	_, err := c.client.SendMessage(stdctx.Background(), c.event.Info.Chat, c.client.BuildEdit(c.event.Info.Chat, id, content))
	return err
}

// EditText replaces the text of one of the bot's own text messages.
func (c *Ctx) EditText(id, text string) error {
	return c.EditMessage(id, &waE2E.Message{
		ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text)},
	})
}

// RevokeMessage deletes one of the bot's own messages for everyone.
func (c *Ctx) RevokeMessage(id string) error {
	_, err := c.client.SendMessage(stdctx.Background(), c.event.Info.Chat, c.client.BuildRevoke(c.event.Info.Chat, waTypes.EmptyJID, id))
	return err
}

func (c *Ctx) SendInteractiveHTML(htmlContent string) (whatsmeow.SendResponse, error) {
	responseID := uuid.New().String()

	payload := map[string]interface{}{
		"response_id": responseID,
		"sections": []map[string]interface{}{
			{
				"view_model": map[string]interface{}{
					"primitive": map[string]interface{}{
						"__typename":      "GenAIaeacdsnwHtmlPrimitive",
						"payload":         htmlContent,
						"trusted_sources": []string{},
					},
					"__typename": "GenAISingleLayoutViewModel",
				},
			},
		},
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return whatsmeow.SendResponse{}, err
	}

	msg := &waE2E.Message{
		BotForwardedMessage: &waE2E.FutureProofMessage{
			Message: &waE2E.Message{
				RichResponseMessage: &waE2E.AIRichResponseMessage{
					MessageType: waAICommonDeprecated.AIRichResponseMessageType(1).Enum(),
					Submessages: []*waAICommonDeprecated.AIRichResponseSubMessage{
						{
							MessageType: waAICommonDeprecated.AIRichResponseSubMessageType(2).Enum(),
							MessageText: proto.String("Game Center"),
						},
					},
					UnifiedResponse: &waAICommon.AIRichResponseUnifiedResponse{
						Data: data,
					},
					ContextInfo: &waE2E.ContextInfo{
						ForwardingScore: proto.Uint32(1),
						IsForwarded:     proto.Bool(true),
						ForwardedAiBotMessageInfo: &waAICommon.ForwardedAIBotMessageInfo{
							BotJID: proto.String("867051314767696@bot"),
						},
					},
				},
			},
		},
	}

	return c.client.SendMessage(stdctx.Background(), c.event.Info.Chat, msg, whatsmeow.SendRequestExtra{
		ID: responseID,
	})
}
