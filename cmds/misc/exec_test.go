package misc

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSplitExecOutput(t *testing.T) {
	output := strings.Repeat("界", 2001)
	parts := splitExecOutput(output)
	if len(parts) != 2 || utf8.RuneCountInString(parts[0]) != 2000 || parts[1] != "界" {
		t.Fatalf("splitExecOutput returned %d parts with rune lengths %v", len(parts), []int{utf8.RuneCountInString(parts[0]), utf8.RuneCountInString(parts[1])})
	}
}

func TestCappedBuffer(t *testing.T) {
	b := &cappedBuffer{max: 4}
	if n, _ := b.Write([]byte("abcdef")); n != 6 || b.String() != "abcd" {
		t.Fatalf("got n=%d %q, want 6 \"abcd\"", n, b.String())
	}
	b.Write([]byte("x"))
	if b.String() != "abcd" {
		t.Fatalf("buffer grew past max: %q", b.String())
	}
}
