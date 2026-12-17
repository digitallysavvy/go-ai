package ai_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock"
	"github.com/digitallysavvy/go-ai/pkg/providers/cohere"
	"github.com/digitallysavvy/go-ai/pkg/providers/google"
	"github.com/digitallysavvy/go-ai/pkg/providers/groq"
	"github.com/digitallysavvy/go-ai/pkg/providers/mistral"
	"github.com/digitallysavvy/go-ai/pkg/providers/moonshot"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providers/xai"
)

// v060c5Wire has the three nullable shapes SchemaFor writes: a plain string
// (type array), an integer (anyOf) and an object (anyOf).
type v060c5Wire struct {
	Location *string          `json:"location"`
	Count    *int             `json:"count"`
	Child    *v060c5WireInner `json:"child"`
}

type v060c5WireInner struct {
	A string `json:"a"`
}

// v060c5CaptureTransport records every request body and answers 400, so the
// call ends after the provider has built and sent its request (no network,
// no listener).
type v060c5CaptureTransport struct {
	mu     sync.Mutex
	bodies [][]byte
}

func (c *v060c5CaptureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
		_ = r.Body.Close()
	}
	c.mu.Lock()
	c.bodies = append(c.bodies, body)
	c.mu.Unlock()
	return &http.Response{
		StatusCode: http.StatusBadRequest,
		Status:     "400 Bad Request",
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewReader([]byte(`{"error":{"message":"captured","type":"invalid_request_error"}}`))),
		Request:    r,
	}, nil
}

func (c *v060c5CaptureTransport) take() [][]byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.bodies
	c.bodies = nil
	return out
}

// v060c5FindSchema returns the first object schema in v whose properties hold
// location, count and child.
func v060c5FindSchema(v interface{}) map[string]interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		if props, ok := x["properties"].(map[string]interface{}); ok {
			_, a := props["location"]
			_, b := props["count"]
			_, c := props["child"]
			if a && b && c {
				return x
			}
		}
		for _, e := range x {
			if s := v060c5FindSchema(e); s != nil {
				return s
			}
		}
	case []interface{}:
		for _, e := range x {
			if s := v060c5FindSchema(e); s != nil {
				return s
			}
		}
	}
	return nil
}

// v060c5Draft07 is the marker TS zodSchema writes at a schema root.
const v060c5Draft07 = "http://json-schema.org/draft-07/schema#"

// v060c5CheckWire asserts the nullable shapes reached the request body
// untouched by the provider and that every nullable field is required, and
// that the schema root carries the draft-07 "$schema" marker exactly when TS
// sends it (wantMarker).
func v060c5CheckWire(t *testing.T, bodies [][]byte, wantMarker bool) {
	t.Helper()
	if len(bodies) == 0 {
		t.Fatal("the provider sent no request")
	}
	var doc interface{}
	if err := json.Unmarshal(bodies[0], &doc); err != nil {
		t.Fatalf("request body is not JSON: %v\n%s", err, bodies[0])
	}
	s := v060c5FindSchema(doc)
	if s == nil {
		t.Fatalf("schema not found in the request body:\n%s", bodies[0])
	}
	if marker, has := s["$schema"]; has != wantMarker || (has && marker != v060c5Draft07) {
		t.Errorf("$schema = %v (present %v), want present %v (%s)", marker, has, wantMarker, v060c5Draft07)
	}
	props := s["properties"].(map[string]interface{})
	loc, _ := props["location"].(map[string]interface{})
	if !reflect.DeepEqual(loc["type"], []interface{}{"string", "null"}) || loc["anyOf"] != nil {
		t.Errorf("location = %v, want type [string null]", loc)
	}
	for _, name := range []string{"count", "child"} {
		p, _ := props[name].(map[string]interface{})
		anyOf, _ := p["anyOf"].([]interface{})
		if len(anyOf) != 2 || !reflect.DeepEqual(anyOf[1], map[string]interface{}{"type": "null"}) {
			t.Errorf("%s = %v, want anyOf [T, {type: null}]", name, p)
		}
	}
	req := map[string]bool{}
	list, _ := s["required"].([]interface{})
	for _, r := range list {
		if n, ok := r.(string); ok {
			req[n] = true
		}
	}
	for _, name := range []string{"location", "count", "child"} {
		if !req[name] {
			t.Errorf("required = %v, want it to hold %q", list, name)
		}
	}
}

// Every provider that transforms or inspects a tool or output schema (OpenAI
// strict normalization, Anthropic sanitizing and native-output selection,
// Bedrock strict check, Google const sanitizing, Moonshot MFJS normalization)
// and the plain pass-through providers send the nullable shapes as SchemaFor
// writes them, for a tool and for an object output.
func TestV060Core5NullableSchemaReachesEachProviderWire(t *testing.T) {
	capture := &v060c5CaptureTransport{}
	client := &http.Client{Transport: capture}
	key := "FAKE-test-key"
	mk := func(m provider.LanguageModel, err error) func() (provider.LanguageModel, error) {
		return func() (provider.LanguageModel, error) { return m, err }
	}
	// stripObject: TS strips "$schema" from the object output schema
	// (moonshot: const { $schema, ...schema } in its response format); every
	// provider keeps it on a tool input schema.
	rows := []struct {
		name        string
		model       func() (provider.LanguageModel, error)
		stripObject bool
	}{
		{"openai chat", mk(openai.New(openai.Config{APIKey: key, BaseURL: "https://example.invalid/v1", HTTPClient: client}).ChatModel("gpt-4o")), false},
		{"openai responses", mk(openai.New(openai.Config{APIKey: key, BaseURL: "https://example.invalid/v1", HTTPClient: client}).ResponsesModel("gpt-4o")), false},
		{"anthropic", mk(anthropic.New(anthropic.Config{APIKey: key, BaseURL: "https://example.invalid/v1", HTTPClient: client}).LanguageModel("claude-sonnet-4-5")), false},
		{"bedrock anthropic", mk(bedrock.New(bedrock.Config{AWSAccessKeyID: "AKIAIOSFODNN7EXAMPLE", AWSSecretAccessKey: "FAKEsecretFAKEsecret", Region: "us-east-1", BaseURL: "https://example.invalid", HTTPClient: client}).LanguageModel("us.anthropic.claude-sonnet-4-5-20250929-v1:0")), false},
		{"bedrock nova", mk(bedrock.New(bedrock.Config{AWSAccessKeyID: "AKIAIOSFODNN7EXAMPLE", AWSSecretAccessKey: "FAKEsecretFAKEsecret", Region: "us-east-1", BaseURL: "https://example.invalid", HTTPClient: client}).LanguageModel("amazon.nova-pro-v1:0")), false},
		{"google", mk(google.New(google.Config{APIKey: key, BaseURL: "https://example.invalid/v1beta", HTTPClient: client}).LanguageModel("gemini-2.5-flash")), false},
		{"moonshot", mk(moonshot.New(moonshot.Config{APIKey: key, BaseURL: "https://example.invalid/v1", HTTPClient: client}).LanguageModel("kimi-k2-0905-preview")), true},
		{"mistral", mk(mistral.New(mistral.Config{APIKey: key, BaseURL: "https://example.invalid/v1", HTTPClient: client}).LanguageModel("mistral-large-latest")), false},
		{"groq", mk(groq.New(groq.Config{APIKey: key, BaseURL: "https://example.invalid/openai/v1", HTTPClient: client}).LanguageModel("llama-3.3-70b-versatile")), false},
		{"xai", mk(xai.New(xai.Config{APIKey: key, BaseURL: "https://example.invalid/v1", HTTPClient: client}).LanguageModel("grok-4")), false},
		{"cohere", mk(cohere.New(cohere.Config{APIKey: key, BaseURL: "https://example.invalid/v2", HTTPClient: client}).LanguageModel("command-a-03-2025")), false},
	}
	tool, err := ai.NewTool[v060c5Wire, string]("lookup", "look up", func(context.Context, v060c5Wire, types.ToolExecutionOptions) (string, error) {
		return "", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	zero := 0
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			model, err := row.model()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second) // watchdog
			defer cancel()

			capture.take()
			_, _ = ai.GenerateText(ctx, ai.GenerateTextOptions{Model: model, Prompt: "hi", Tools: []types.Tool{tool}, MaxRetries: &zero})
			t.Run("tool", func(t *testing.T) { v060c5CheckWire(t, capture.take(), true) })

			_, _ = ai.GenerateObject(ctx, ai.GenerateObjectOptions{Model: model, Prompt: "hi", Schema: ai.SchemaFor[v060c5Wire](), MaxRetries: &zero})
			t.Run("object", func(t *testing.T) { v060c5CheckWire(t, capture.take(), !row.stripObject) })
			if ctx.Err() != nil {
				t.Fatal("watchdog: the calls did not end")
			}
		})
	}
}
