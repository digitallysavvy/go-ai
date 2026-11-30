package vercel

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// v0.5.3 and the TS vercel provider send no stream_options on a streaming chat
// request (the v0.5.3 into v0.6.0 merge dropped the flag that did this).
func TestR110provfixVercelStreamSendsNoStreamOptions(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	m, err := New(Config{APIKey: "k", BaseURL: srv.URL}).LanguageModel("m")
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.DoStream(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, e := s.Next(); e != nil {
			break
		}
	}
	_ = s.Close()
	if !strings.Contains(body, `"stream":true`) || strings.Contains(body, "stream_options") {
		t.Fatalf("stream body = %s", body)
	}
}
