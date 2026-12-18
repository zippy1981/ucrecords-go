package cli

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

// closedOllama returns the address of a server that has been shut down, so nothing answers there.
func closedOllama(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	return url
}

func TestRPCAnswersOneRequestPerLine(t *testing.T) {
	var out, errw bytes.Buffer
	stdin := strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"ping"}` + "\n")
	code := runRPC([]string{"--db", storetest.New(t), "--ollama-url", closedOllama(t)}, stdin, &out, &errw)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errw.String())
	}
	if !strings.Contains(out.String(), `"id":7`) || !strings.Contains(out.String(), `"version"`) {
		t.Errorf("stdout = %q", out.String())
	}
}

func TestRPCSearchFallsBackToKeyword(t *testing.T) {
	var out, errw bytes.Buffer
	stdin := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"search_passages","params":{"question":"bike lane"}}` + "\n")
	code := runRPC([]string{
		"--db", storetest.New(t),
		"--ollama-url", closedOllama(t),
	}, stdin, &out, &errw)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errw.String())
	}
	if !strings.Contains(out.String(), `"mode_used":"keyword"`) {
		t.Errorf("no keyword fallback in %q", out.String())
	}
}

func TestRPCUsageErrorExitsTwo(t *testing.T) {
	var out, errw bytes.Buffer
	if code := runRPC([]string{"--no-such-flag"}, strings.NewReader(""), &out, &errw); code != 2 {
		t.Errorf("exit %d, want 2", code)
	}
}

func TestRPCIsInUsage(t *testing.T) {
	if !strings.Contains(usage(), "ucr rpc") {
		t.Error("usage does not list ucr rpc")
	}
}

func TestRPCSearchIsOverWholeDocumentsUnlessTheSettingIsOff(t *testing.T) {
	request := `{"jsonrpc":"2.0","id":1,"method":"search_passages","params":{"question":"budget","mode":"keyword"}}` + "\n"
	for _, tc := range []struct {
		setting string
		found   bool
	}{{"", true}, {"1", true}, {"0", false}} {
		t.Setenv("UCR_SEARCH_WHOLE_DOCUMENT", tc.setting)
		var out, errw bytes.Buffer
		code := runRPC([]string{"--db", storetest.New(t), "--ollama-url", closedOllama(t)},
			strings.NewReader(request), &out, &errw)
		if code != 0 {
			t.Fatalf("exit %d, stderr %q", code, errw.String())
		}
		if got := strings.Contains(out.String(), "agenda-0202.pdf"); got != tc.found {
			t.Errorf("UCR_SEARCH_WHOLE_DOCUMENT=%q: found the budget agenda = %v, want %v\n%s",
				tc.setting, got, tc.found, out.String())
		}
	}
}
