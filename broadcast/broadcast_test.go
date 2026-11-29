package broadcast

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
)

func TestParseFlag(t *testing.T) {
	tests := []struct {
		args      []string
		wantGroup bool
		wantText  string
	}{
		{nil, false, ""},
		{[]string{"halo", "semua"}, false, "halo semua"},
		{[]string{"-g", "khusus", "grup"}, true, "khusus grup"},
		{[]string{"-G"}, true, ""},
		// a leading non-flag word must not be swallowed
		{[]string{"-h", "halo"}, false, "-h halo"},
	}
	for _, tt := range tests {
		opts, text := ParseFlag(tt.args)
		if opts.GroupOnly != tt.wantGroup || text != tt.wantText {
			t.Errorf("ParseFlag(%q) = (%v, %q), want (%v, %q)", tt.args, opts.GroupOnly, text, tt.wantGroup, tt.wantText)
		}
	}
}

// A rate-limit answer must add a backoff, not drop the remaining targets, and
// every recipient gets a gap even when the server never complains.
func TestConfiguredDelays(t *testing.T) {
	if defaultPause <= 0 || Pause() != defaultPause {
		t.Fatalf("pause = %v", defaultPause)
	}
	if gap <= 0 || Gap() != gap {
		t.Fatalf("gap = %v", gap)
	}
	if Gap() > Pause() {
		t.Fatalf("gap %v should not exceed the rate-limit pause %v", gap, defaultPause)
	}
}

func TestIsRateLimited(t *testing.T) {
	if !isRateLimited(&whatsmeow.IQError{Code: 420}) {
		t.Error("420 should count as rate limited")
	}
	if !isRateLimited(&whatsmeow.IQError{Code: 429}) {
		t.Error("429 should count as rate limited")
	}
	if !isRateLimited(errors.New("server returned error 420")) {
		t.Error("plain 420 text should count as rate limited")
	}
	if isRateLimited(errors.New("that group does not exist")) {
		t.Error("a dead group must not be treated as a rate limit")
	}
}

func TestSleepCtxCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if sleepCtx(ctx, 5*time.Second) {
		t.Fatal("sleepCtx returned true for a cancelled context")
	}
	if time.Since(start) > time.Second {
		t.Fatal("sleepCtx did not return promptly after cancel")
	}
	if !sleepCtx(context.Background(), time.Millisecond) {
		t.Fatal("sleepCtx did not survive a full sleep")
	}
}
