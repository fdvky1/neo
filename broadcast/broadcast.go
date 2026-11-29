// Package broadcast sends one text message to every chat recorded in the
// database. It is shared by the /broadcast command and the dashboard page.
package broadcast

import (
	"context"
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
	Groups  int `json:"groups"`
	Users   int `json:"users"`
	Sent    int `json:"sent"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped"` // invalid JIDs never attempted
	Done    int `json:"done"`    // attempts made, sent + failed + skipped
	Total   int `json:"total"`
	Paused  int `json:"paused"` // rate-limit answers seen, each added a delay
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

const (
	// gap is the delay before every recipient, rate limited or not. Bursting a
	// fan-out is what triggers the limits in the first place.
	gap = 2 * time.Second
	// defaultPause is the extra delay after a 420/429 answer. A 420 often just
	// means a group was left or deleted, so halting on it throws away the
	// remaining chats; pausing and moving on is the safer trade.
	defaultPause = 15 * time.Second
)

// Send delivers text to every recorded chat. Groups and users are sent one at a
// time with a short gap; a rate-limit answer pauses instead of aborting.
//
// report, when set, is called after each attempt with a result snapshot. The
// dashboard uses it to answer the HTTP request before the send finishes.
func Send(ctx context.Context, client *whatsmeow.Client, text string, opts Options, report func(Result)) Result {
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
	res.Total = len(strs)

	msg := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text)}}
	for i, raw := range strs {
		if i > 0 {
			// shortcut: fixed gap, tune if larger lists still hit limits.
			if !sleepCtx(ctx, gap) {
				return res // stopped
			}
		}

		got, rateLimited := send(ctx, client, msg, raw)
		res.Done++
		switch got {
		case sent:
			res.Sent++
		case failed:
			res.Failed++
		case skipped:
			res.Skipped++
		}
		if report != nil {
			report(res)
		}

		if rateLimited {
			res.Paused++
			if !sleepCtx(ctx, defaultPause) {
				return res // stopped
			}
		}
	}
	return res
}

type outcome int

const (
	sent outcome = iota
	failed
	skipped
)

// send attempts one target, reporting the outcome and whether the failure was
// a rate-limit answer rather than a dead or invalid chat.
func send(ctx context.Context, client *whatsmeow.Client, msg *waE2E.Message, raw string) (outcome, bool) {
	jid, err := types.ParseJID(raw)
	if err != nil {
		log.Printf("broadcast: skip %q: %v", raw, err)
		return skipped, false
	}
	if _, err := client.SendMessage(ctx, jid, msg); err != nil {
		log.Printf("broadcast: send %s: %v", raw, err)
		return failed, isRateLimited(err)
	}
	return sent, false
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

// Pause is the backoff applied after each rate-limit answer, for messages.
func Pause() time.Duration { return defaultPause }

// Gap is the delay before every recipient, so a broadcast never bursts.
func Gap() time.Duration { return gap }

// sleepCtx waits for d, returning false if ctx ended first. A broadcast can run
// for minutes, so every sleep must be interruptible.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
