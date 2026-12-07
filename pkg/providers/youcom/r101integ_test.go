package youcom

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r101integRoundTrip func(*http.Request) (*http.Response, error)

func (f r101integRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The You.com response bodies are read with the shared 2 GiB limit (TS
// createJsonResponseHandler).
func TestR101integResponseBodyIsBounded(t *testing.T) {
	client := &http.Client{Transport: r101integRoundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Request: r, ContentLength: 3 << 30,
			Header: http.Header{"Content-Type": {"application/json"}, "Content-Length": {"3221225472"}},
			Body:   io.NopCloser(strings.NewReader(`{"results":{"web":[]}}`))}, nil
	})}
	tool := YouSearch(YouToolsConfig{APIKey: "test-key", BaseURL: "https://you.test", HTTPClient: client})
	_, err := tool.Execute(t.Context(), map[string]interface{}{"query": "golang"}, types.ToolExecutionOptions{})
	if err == nil || !strings.Contains(err.Error(), "exceeded maximum size") {
		t.Fatalf("err = %v, want the response size limit", err)
	}
}
