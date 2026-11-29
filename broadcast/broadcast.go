// Package broadcast sends one text message to every chat recorded in the
// database. It is shared by the /broadcast command and the dashboard page.
package broadcast

import (
	stdctx "context"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"neo/database"

	"go.mau.fi/whatsmeow"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// Options selects the recipients.
type Options struct {
	GroupOnly bool
}

// Result reports what happened to each recipient.
type Result struct {
	Groups    int    `json:"groups"`
	Users     int    `json:"users"`
	Sent      int    `json:"sent"`
	Failed    int    `json:"failed"`
	Remaining int    `json:"remaining"`
	Aborted   string `json:"aborted,omitempty"` // why sending stopped early
}

// Counts returns how many groups and users a broadcast would reach.
func Counts() (groups, users int) {
	targets, err := database.LoadTargets()
	if err != nil {
		log.Printf("broadcast: load targets: %v", err)
		return 0, 0
	}
	return len(targets.Groups), len(targets.Users)
}

// Send delivers text to every recorded chat. Groups and users are sent one at a
// time with a short gap: blasting them at once gets the account rate limited.
func Send(client *whatsmeow.Client, text string, opts Options) Result {
	var res Result

	targets, err := database.LoadTargets()
	if err != nil {
		log.Printf("broadcast: load targets: %v", err)
		return res
	}
	res.Groups = len(targets.Groups)
	if !opts.GroupOnly {
		res.Users = len(targets.Users)
	}

	strs := targets.Groups
	if !opts.GroupOnly {
		strs = append(strs, targets.Users...)
	}

	msg := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text)}}
	for i, raw := range strs {
		jid, err := types.ParseJID(raw)
		if err != nil {
			log.Printf("broadcast: skip %q: %v", raw, err)
			res.Failed++
			continue
		}
		if _, err := client.SendMessage(stdctx.Background(), jid, msg); err != nil {
			log.Printf("broadcast: send %s: %v", raw, err)
			res.Failed++
			// A limit means the rest will fail too and only make it worse.
			if isRateLimited(err) {
				res.Aborted = "WhatsApp rate limit reached"
				res.Remaining = len(strs) - i - 1
				return res
			}
			continue
		}
		res.Sent++
		// shortcut: fixed 2s gap, tune if larger lists still hit limits.
		time.Sleep(2 * time.Second)
	}
	return res
}

// isRateLimited reports a 420 / rate-overlimit rejection from the server.
func isRateLimited(err error) bool {
	var iqErr *whatsmeow.IQError
	if errors.As(err, &iqErr) {
		return iqErr.Code == 420 || iqErr.Code == 429
	}
	return strings.Contains(err.Error(), "420") ||
		strings.Contains(err.Error(), "rate-overlimit") ||
		strings.Contains(err.Error(), "rate limit")
}

// ParseFlag reads a leading "-g" flag and returns the remaining text.
func ParseFlag(args []string) (Options, string) {
	var opts Options
	rest := args
	if len(rest) > 0 && strings.EqualFold(rest[0], "-g") {
		opts.GroupOnly = true
		rest = rest[1:]
	}
	return opts, strings.TrimSpace(strings.Join(rest, " "))
}

// mu keeps dashboard and command broadcasts from running at the same time.
var mu sync.Mutex

// TryLock reserves the broadcast slot for the caller.
func TryLock() bool { return mu.TryLock() }

// Unlock releases it.
func Unlock() { mu.Unlock() }
