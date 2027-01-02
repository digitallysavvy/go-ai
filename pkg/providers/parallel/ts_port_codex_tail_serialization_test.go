package parallel

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Pin the K9 credential boundary on the restored decision request.
func TestTSPortCodexTailParallelSerializesWithoutCredentials(t *testing.T) {
	const base = "https://example.com/v1"
	original := codexTailParallelFixture("test-", "key")
	restoredKey := codexTailParallelFixture("restored-", "key")
	t.Setenv("PARALLEL_API_KEY", restoredKey)
	m, err := New(Config{BaseURL: base, APIKey: original}).DecisionModel("fast")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(m.(*DecisionModel).Serialize())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(original)) {
		t.Fatal("model serialization retained the API key")
	}
	var data provider.SerializedModel
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	if data.ModelID != "fast" || data.Config["BaseURL"] != base {
		t.Fatalf("serialized model metadata = %s/%v", data.ModelID, data.Config["BaseURL"])
	}
	restored, err := provider.DeserializeDecisionModel(data)
	if err != nil {
		t.Fatal(err)
	}
	response, err := json.Marshal(r85toolsFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	var calls int
	restored.(*DecisionModel).provider.client = internalhttp.NewClient(internalhttp.Config{BaseURL: data.Config["BaseURL"].(string), HTTPClient: &http.Client{Transport: codexTailParallelTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != base+"/decisions" || r.Header.Get("X-API-Key") != restoredKey {
			t.Errorf("restored request URL or credential differs from the runtime contract")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(response))}, nil
	})}})
	if _, err := restored.DoDecide(t.Context(), r85toolsOptions()); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("restored requests = %d, want 1", calls)
	}
}

type codexTailParallelTransport func(*http.Request) (*http.Response, error)

func (f codexTailParallelTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func codexTailParallelFixture(prefix, body string) string                              { return prefix + body }
