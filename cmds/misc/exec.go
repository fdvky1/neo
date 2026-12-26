package misc

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"

	hc "neo/context"
	"neo/core"
)

func init() { core.Default.Register(Exec) }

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

	cmd := exec.Command("/bin/sh", "-c", command)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err := cmd.Run()
	result := strings.TrimSpace(output.String())
	if result == "" {
		result = "(tidak ada output)"
	}
	if err != nil {
		result = fmt.Sprintf("❌ %v\n%s", err, result)
	}
	for _, part := range splitExecOutput(result) {
		ctx.Reply(part)
	}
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
