package mcpserver

import (
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

func TestSearchReturnsUpToAHundredPassages(t *testing.T) {
	path := storetest.New(t)
	storetest.AddDocuments(t, path, 110)
	s := connect(t, Config{DBPath: path, WholeDocument: true})
	for limit, want := range map[int]int{0: 5, 25: 25, 100: 100, 500: 100} {
		var res SearchResult
		call(t, s, "search_passages", map[string]any{"question": "library", "mode": "keyword", "limit": limit}, &res)
		if len(res.Passages) != want {
			t.Errorf("limit %d returned %d passages, want %d", limit, len(res.Passages), want)
		}
	}
}
