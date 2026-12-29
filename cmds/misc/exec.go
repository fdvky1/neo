package misc

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	hc "neo/context"
	"neo/core"
)

func init() { core.Default.Register(Exec) }

const (
	// execTimeout kills runaway commands (e.g. `yes`, `tail -f`) so they do not
	// pin a goroutine and an ever-growing buffer forever.
	execTimeout = time.Minute
	// execMaxParts caps the reply at a few messages; a flood of chunks is what
	// gets a number flagged.
	execMaxParts = 4
)

var Exec = &core.Command{
	Name:        "exec",
	Aliases:     []string{"$"},
	Category:    "owner",
	Description: "Menjalankan perintah shell di host bot",
	Usage:       "exec <perintah>",
	Example:     "exec uptime",
	Guide:       "Hanya bisa dipakai dari akun bot sendiri.",
	Run:         runExec,
}

func runExec(ctx *hc.Ctx) {
	if !ctx.IsFromMe() {
		ctx.Reply("⚠️ Perintah ini hanya bisa dijalankan dari akun bot sendiri.")
		return
	}
	command := ctx.FullArgs()
	if command == "" {
		ctx.Usage("Perintah shell tidak boleh kosong.")
		return
	}

	runCtx, cancel := context.WithTimeout(context.Background(), execTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "/bin/sh", "-c", command)
	output := &cappedBuffer{max: 64 << 10}
	cmd.Stdout, cmd.Stderr = output, output
	// Children that keep the pipe open must not hold Run past the kill.
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	result := strings.TrimSpace(output.String())
	if result == "" {
		result = "(tidak ada output)"
	}
	if err != nil {
		result = fmt.Sprintf("❌ %v\n%s", err, result)
	}
	parts := splitExecOutput(result)
	if len(parts) > execMaxParts {
		parts = append(parts[:execMaxParts], fmt.Sprintf("… (%d bagian lagi dipotong)", len(parts)-execMaxParts))
	}
	for _, part := range parts {
		ctx.Reply(part)
	}
}

// cappedBuffer keeps the first max bytes and silently drops the rest, so a
// chatty command cannot grow memory without bound before the timeout hits.
type cappedBuffer struct {
	bytes.Buffer
	max int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func splitExecOutput(output string) []string {
	runes := []rune(output)
	var parts []string
	for len(runes) > 0 {
		n := min(2000, len(runes))
		parts = append(parts, string(runes[:n]))
		runes = runes[n:]
	}
	return parts
}
