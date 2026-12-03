package libfx

import (
	"net/http"
	"strings"
	"testing"
)

func TestR116sweepdroppedAllowlistFetchRejectsMistypedEntry(t *testing.T) {
	for _, bad := range []string{"ht!tp://bad", "no-scheme.example", "https://", ""} {
		_, err := NewAllowlistFetch(&http.Client{}, []string{"https://ok.example", bad})
		if err == nil || !strings.Contains(err.Error(), bad) {
			t.Errorf("entry %q: err = %v", bad, err)
		}
	}
	if _, err := NewAllowlistFetch(&http.Client{}, []string{"https://ok.example", "https://x.ai/cli/stable"}); err != nil {
		t.Fatal(err)
	}
}
