package media

import (
	"bytes"
	stdctx "context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	hc "neo/context"
	"neo/core"
	"neo/helper"

	"go.mau.fi/whatsmeow"
)

type quoteAPIRequest struct {
	Type            string         `json:"type"`
	Format          string         `json:"format"`
	BackgroundColor string         `json:"backgroundColor"`
	Width           int            `json:"width"`
	Height          int            `json:"height"`
	Scale           int            `json:"scale"`
	Messages        []quoteMessage `json:"messages"`
}

type quoteMessage struct {
	Entities     []any              `json:"entities"`
	Avatar       bool               `json:"avatar"`
	From         quoteFrom          `json:"from"`
	Text         string             `json:"text,omitempty"`
	Media        *quoteMedia        `json:"media,omitempty"`
	ReplyMessage *quoteReplyMessage `json:"replyMessage,omitempty"`
}

type quoteFrom struct {
	ID    string     `json:"id"`
	Name  string     `json:"name"`
	Photo quotePhoto `json:"photo"`
}

type quotePhoto struct {
	URL                string `json:"url,omitempty"`
	CreateImageLatters bool   `json:"createImageLatters,omitempty"`
}

type quoteMedia struct {
	URL string `json:"url,omitempty"`
}

type quoteReplyMessage struct {
	ChatID string `json:"chatId,omitempty"`
	Name   string `json:"name,omitempty"`
	Text   string `json:"text,omitempty"`
}

type quoteAPIResponse struct {
	Result struct {
		Image string `json:"image"`
	} `json:"result"`
	Image string `json:"image"`
}

func init() { core.Default.Register(Quote) }

var Quote = &core.Command{
	Name:        "quote",
	Aliases:     []string{"q", "qc"},
	Category:    "media",
	Description: "Membuat stiker kutipan dari teks atau pesan yang dibalas",
	Usage:       "quote <teks> [--img]",
	Example:     "quote --img (balas pesan)  |  quote halo semua",
	Run: func(ctx *hc.Ctx) {
		quoteURL := os.Getenv("QUOTE_URL")
		if quoteURL == "" {
			ctx.Reply("⚙️ Fitur quote belum dikonfigurasi (QUOTE_URL kosong).")
			return
		}

		msg := ctx.Message()
		quoted := hc.GetQuotedMessage(msg)
		quotedCtx := hc.GetContextInfo(msg)

		sendAsImage := false
		var words []string
		for _, a := range ctx.Arguments() {
			// Smart dashes come from iOS/macOS keyboards.
			if a == "--img" || a == "-img" || a == "—img" || a == "–img" {
				sendAsImage = true
				continue
			}
			words = append(words, a)
		}

		textArgs := strings.Join(words, " ")
		text := textArgs
		if text == "" {
			text = hc.Text(quoted)
		}
		if text == "" {
			ctx.Usage("Teks kutipan kosong.")
			return
		}

		senderJID := ctx.SenderJID()
		senderName := hc.SenderName(ctx.Event())

		quotedSenderJID, hasQuotedSender := hc.ParseJID(quotedCtx.GetParticipant())
		var quotedSenderName string
		if hasQuotedSender {
			quotedSenderJID = quotedSenderJID.ToNonAD()
			quotedSenderName = hc.GetContactName(ctx.Client(), quotedSenderJID)
		}

		// Replying to someone without typing text quotes that person instead.
		if textArgs == "" && hasQuotedSender {
			senderJID, senderName = quotedSenderJID, quotedSenderName
		}

		photo := quotePhoto{CreateImageLatters: true}
		if pic, err := ctx.Client().GetProfilePictureInfo(stdctx.Background(), senderJID, &whatsmeow.GetProfilePictureParams{}); err == nil && pic != nil && pic.URL != "" {
			photo.URL = pic.URL
			photo.CreateImageLatters = false
		}

		var replyMsg *quoteReplyMessage
		if textArgs != "" && hasQuotedSender {
			if quotedText := hc.Text(quoted); quotedText != "" {
				replyMsg = &quoteReplyMessage{
					ChatID: quotedSenderJID.User,
					Name:   quotedSenderName,
					Text:   quotedText,
				}
			}
		}

		size := 520
		if len(text) >= 170 {
			size = 1024
		}

		payload := quoteAPIRequest{
			Type:            "quote",
			Format:          "webp",
			BackgroundColor: "#1b1429",
			Width:           size,
			Height:          size,
			Scale:           2,
			Messages: []quoteMessage{{
				Entities:     []any{},
				Avatar:       true,
				From:         quoteFrom{ID: senderJID.User, Name: senderName, Photo: photo},
				Text:         text,
				ReplyMessage: replyMsg,
			}},
		}

		imageData, err := callQuoteAPI(quoteURL, payload)
		if err != nil {
			ctx.Reply("❌ " + err.Error())
			return
		}

		if sendAsImage {
			ctx.SendImage(imageData, "")
			return
		}

		stickerData, err := helper.InjectExif(imageData, "Quote", "Bot")
		if err != nil {
			ctx.SendSticker(imageData) // raw webp still works as a sticker
			return
		}
		ctx.SendSticker(stickerData)
	},
}

// quoteHTTP bounds the renderer call: an unreachable quote server must not
// hold a command goroutine open forever.
var quoteHTTP = &http.Client{Timeout: 60 * time.Second}

func callQuoteAPI(quoteURL string, payload quoteAPIRequest) ([]byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("gagal menyiapkan permintaan: %w", err)
	}
	postReq, err := http.NewRequest(http.MethodPost, quoteURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("gagal menyiapkan permintaan: %w", err)
	}
	postReq.Header.Set("Content-Type", "application/json")

	resp, err := quoteHTTP.Do(postReq)
	if err != nil {
		return nil, fmt.Errorf("gagal menghubungi layanan quote: %w", err)
	}
	defer resp.Body.Close()

	var out quoteAPIResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("layanan quote membalas tidak valid (%d): %w", resp.StatusCode, err)
	}

	imageB64 := out.Result.Image
	if imageB64 == "" {
		imageB64 = out.Image
	}
	if imageB64 == "" {
		return nil, fmt.Errorf("layanan quote tidak mengembalikan gambar (%d)", resp.StatusCode)
	}

	imageData, err := base64.StdEncoding.DecodeString(imageB64)
	if err != nil {
		return nil, fmt.Errorf("gagal membaca gambar dari layanan quote: %w", err)
	}
	return imageData, nil
}
