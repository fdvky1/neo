package download

import (
	"testing"

	"neo/api"
)

func TestLastWithURL(t *testing.T) {
	formats := []api.YtFormat{{URL: "sd"}, {URL: "hd"}, {URL: ""}}
	if got, ok := lastWithURL(formats); !ok || got.URL != "hd" {
		t.Fatalf("lastWithURL = %+v, %v; want hd", got, ok)
	}

	if _, ok := lastWithURL([]api.YtFormat{{URL: ""}}); ok {
		t.Fatal("lastWithURL accepted a format without URL")
	}
	if _, ok := lastWithURL(nil); ok {
		t.Fatal("lastWithURL accepted an empty list")
	}
}
