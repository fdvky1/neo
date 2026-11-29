package broadcast

import "testing"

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
