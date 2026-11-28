package group

import "testing"

func TestParseFilter(t *testing.T) {
	key, content, err := parseFilter("Rules|Baca rules dulu ya|jangan spam")
	if err != nil || key != "rules" || content != "Baca rules dulu ya|jangan spam" {
		t.Fatalf("parseFilter = (%q, %q, %v)", key, content, err)
	}

	for _, bad := range []string{"tanpa pemisah", "|isi", "kata|"} {
		if _, _, err := parseFilter(bad); err == nil {
			t.Errorf("parseFilter(%q) accepted invalid payload", bad)
		}
	}
}
