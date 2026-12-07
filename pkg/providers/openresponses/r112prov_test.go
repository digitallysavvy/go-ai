package openresponses

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r112provBoom struct{ A string }

func (r112provBoom) MarshalJSON() ([]byte, error) { panic("r112prov boom") }

type r112provRefuses struct{ A string }

func (r112provRefuses) MarshalJSON() ([]byte, error) { return nil, errors.New("r112prov refuses") }

type r112provPlain struct {
	Type       string                 `json:"type"`
	Properties map[string]interface{} `json:"properties"`
}

// r112provRun calls DoGenerate with one function tool and returns the error
// and the request bodies the server saw.
func r112provRun(t *testing.T, params interface{}) ([]string, error) {
	t.Helper()
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"r","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	defer srv.Close()
	p := New(Config{BaseURL: srv.URL, APIKey: "k"})
	m, err := p.LanguageModel("m")
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt: types.Prompt{Text: "hi"},
		Tools:  []types.Tool{{Name: "t", Description: "d", Parameters: params}},
	})
	mu.Lock()
	defer mu.Unlock()
	return append([]string(nil), bodies...), err
}

// A tool parameter value that cannot be encoded is an error with no request,
// never a tool sent without its schema; an ordinary typed struct is sent as
// its JSON object (before: both were dropped silently).
func TestR112provToolParametersUnencodable(t *testing.T) {
	for name, v := range map[string]interface{}{"panics": r112provBoom{}, "fails": r112provRefuses{}} {
		t.Run(name, func(t *testing.T) {
			bodies, err := r112provRun(t, v)
			if err == nil || len(bodies) != 0 {
				t.Fatalf("err = %v, requests = %d; want an error and no request", err, len(bodies))
			}
		})
	}
	t.Run("plain struct is sent", func(t *testing.T) {
		bodies, err := r112provRun(t, r112provPlain{Type: "object", Properties: map[string]interface{}{"a": map[string]interface{}{"type": "string"}}})
		if err != nil || len(bodies) != 1 {
			t.Fatalf("err = %v, requests = %d", err, len(bodies))
		}
		if !strings.Contains(bodies[0], `"parameters":{"properties":{"a":{"type":"string"}},"type":"object"}`) && !strings.Contains(bodies[0], `"parameters":{"type":"object","properties":{"a":{"type":"string"}}}`) {
			t.Fatalf("schema not sent: %s", bodies[0])
		}
	})
}

// A bare number as a tool result is its JSON text, as TS JSON.stringify(value)
// writes it: 100000000 (not Go's %v "1e+08"), NaN and Infinity as null.
func TestR112provToolResultNumbersAreJSONText(t *testing.T) {
	cases := []struct {
		name string
		v    interface{}
		want string
	}{
		{"float 1e8", float64(100000000), "100000000"},
		{"float 1e6", float64(1000000), "1000000"},
		{"float 0.1", 0.1, "0.1"},
		{"float32 0.1", float32(0.1), "0.1"},
		{"float 1e21", 1e21, "1e+21"},
		{"float 1.5e-7", 1.5e-7, "1.5e-7"},
		{"NaN", math.NaN(), "null"},
		{"+Inf", math.Inf(1), "null"},
		{"-Inf", math.Inf(-1), "null"},
		{"int", 42, "42"},
		{"bool", true, "true"},
		{"string", "s", "s"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := convertToolResultOutput(types.ToolResultContent{ToolCallID: "c", ToolName: "t", Result: tc.v}, &[]types.Warning{}, "openai")
			if err != nil || got != tc.want {
				t.Fatalf("output = %#v, %v; want %q", got, err, tc.want)
			}
		})
	}
}
