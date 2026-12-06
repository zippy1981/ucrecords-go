package cli

import "testing"

func TestNoFetchTurnsDownloadingOff(t *testing.T) {
	if got := fetchURL(true); got != "" {
		t.Errorf("--no-fetch: fetchURL = %q, want empty", got)
	}
	if got := fetchURL(false); got != databaseURL {
		t.Errorf("default: fetchURL = %q, want %q", got, databaseURL)
	}
}
