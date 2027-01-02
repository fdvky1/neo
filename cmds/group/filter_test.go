package group

import "testing"

func TestParseFilter(t *testing.T) {
	key, content, err := parseFilter("Rules|Baca rules dulu|ya 👨‍👩", ".filter add Rules| Baca  rules\n\ndulu|ya 👨‍👩\n")
	if err != nil || key != "rules" || content != " Baca  rules\n\ndulu|ya 👨‍👩\n" {
		t.Fatalf("parseFilter = (%q, %q, %v)", key, content, err)
	}

	for _, bad := range []string{"tanpa pemisah", "|isi", "kata|", "kata| \n"} {
		if _, _, err := parseFilter(bad, ".filter add "+bad); err == nil {
			t.Errorf("parseFilter(%q) accepted invalid payload", bad)
		}
	}
}
