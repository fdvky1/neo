package download

import (
	"testing"

	"neo/api"
)

func TestParseSearchChoice(t *testing.T) {
	tests := []struct {
		text  string
		total int
		idx   int
		ok    bool
	}{
		{"1", 3, 0, true},
		{" 3 ", 3, 2, true},
		{"0", 3, 0, false},
		{"4", 3, 0, false},
		{"abc", 3, 0, false},
		{"1", 0, 0, false},
	}
	for _, tt := range tests {
		idx, ok := parseSearchChoice(tt.text, tt.total)
		if idx != tt.idx || ok != tt.ok {
			t.Errorf("parseSearchChoice(%q, %d) = (%d, %v), want (%d, %v)",
				tt.text, tt.total, idx, ok, tt.idx, tt.ok)
		}
	}
}

func TestSearchableResultsSkipsBadURL(t *testing.T) {
	results := []api.YtSearchResult{
		{Title: "a", URL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ"},
		{Title: "b", URL: ""},
		{Title: "c", URL: "https://example.com/nope"},
		{Title: "d", URL: "https://youtu.be/dQw4w9WgXcQ"},
	}
	got := searchableResults(results)
	if len(got) != 2 || got[0].Title != "a" || got[1].Title != "d" {
		t.Fatalf("searchableResults = %+v", got)
	}
}
