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

// OmitStreamUsage has no json:"-" tag on purpose (round 112 integrator,
// docs CR item 5): the vercel model serializes as an openai chat model, and
// the restored model must keep the vercel wire (no stream_options), as its
// sibling wrapper flags (OpenAICompatible, IncludeUsage) do. With the tag the
// restored model sends stream_options.include_usage.
func TestR112integVercelStreamOptionsSurviveSerialization(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	t.Setenv("AI_GATEWAY_API_KEY", "k")
	t.Setenv("VERCEL_API_KEY", "k")
	m, err := New(Config{APIKey: "k", BaseURL: srv.URL}).LanguageModel("m")
	if err != nil {
		t.Fatal(err)
	}
	ser, err := provider.SerializeModel(m)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := ser.Config["OmitStreamUsage"]; !ok || v != true {
		t.Fatalf("serialized config misses OmitStreamUsage: %v", ser.Config)
	}
	restored, err := provider.DeserializeModel(ser)
	if err != nil {
		t.Fatal(err)
	}
	s, err := restored.DoStream(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}}})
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
		t.Fatalf("restored stream body = %s", body)
	}
}
