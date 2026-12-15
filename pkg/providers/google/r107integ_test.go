package google

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

func r107integCyclicMap() map[string]interface{} {
	m := map[string]interface{}{"type": "object"}
	m["properties"] = map[string]interface{}{"a": m}
	return m
}

// r107integDoGenerate sends a DoGenerate call with the documented
// ResponseFormat.Schema value s and returns the request body the server saw
// (empty when no request was sent) and the call error.
func r107integDoGenerate(s interface{}) (string, error) {
	var mu sync.Mutex
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		body = string(b)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"{}"}]},"finishReason":"STOP"}]}`)
	}))
	defer srv.Close()
	lm, err := New(Config{APIKey: "test", BaseURL: srv.URL}).LanguageModel("gemini-2.5-flash")
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err = lm.DoGenerate(ctx, &provider.GenerateOptions{
		Prompt:         types.Prompt{Text: "hello"},
		ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: s},
	})
	mu.Lock()
	defer mu.Unlock()
	return body, err
}

func TestR107integProbeChild(t *testing.T) {
	var s interface{}
	switch os.Getenv("R107INTEG_PROBE") {
	case "":
		t.Skip("child only")
	case "simple":
		s = schema.NewSimpleJSONSchema(r107integCyclicMap())
	case "validator":
		s = schema.NewJSONSchema(r107integCyclicMap())
	}
	_, err := r107integDoGenerate(s)
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("DoGenerate error = %v, want the request encoding to report the cycle", err)
	}
}

// Round 107: a cyclic map behind a schema.Schema on ResponseFormat.Schema of
// a direct DoGenerate call overflowed the stack (fatal) in the shared Gemini
// sanitizeResponseJSONSchema (Google and Vertex): its cycle check ran on the
// unresolved Schema value, the sanitizer on the map it resolves to. v0.5.2
// sent such a schema as {}. Each probe runs in a child process because a
// stack overflow cannot be recovered.
func TestR107integResponseSchemaCyclicValidatorIsAnError(t *testing.T) {
	for _, name := range []string{"simple", "validator"} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestR107integProbeChild$")
		cmd.Env = append(os.Environ(), "R107INTEG_PROBE="+name)
		// procgroup stops the probe at the deadline while it is provably
		// unreaped (no handle kill racing the reap; kill-audit-2).
		var buf bytes.Buffer
		cmd.Stdout, cmd.Stderr = &buf, &buf
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		err := procgroup.Run(ctx, cmd, 5*time.Second)
		timedOut := ctx.Err() != nil
		cancel()
		out := buf.Bytes()
		if timedOut {
			t.Fatalf("%s: probe did not finish", name)
		}
		if err != nil {
			if strings.Contains(string(out), "stack overflow") {
				t.Fatalf("%s: DoGenerate overflowed the stack on a cyclic response schema", name)
			}
			t.Fatalf("%s: probe failed: %v\n%s", name, err, out)
		}
	}

	// An acyclic schema.Schema is still resolved and sanitized (const -> enum).
	body, err := r107integDoGenerate(schema.NewJSONSchema(map[string]interface{}{
		"type": "object", "properties": map[string]interface{}{"k": map[string]interface{}{"const": "v"}},
	}))
	if err != nil {
		t.Fatalf("acyclic: %v", err)
	}
	var req struct {
		GenerationConfig struct {
			ResponseJSONSchema json.RawMessage `json:"responseJsonSchema"`
		} `json:"generationConfig"`
	}
	if jerr := json.Unmarshal([]byte(body), &req); jerr != nil {
		t.Fatalf("request body: %v: %s", jerr, body)
	}
	if got, want := string(req.GenerationConfig.ResponseJSONSchema), `{"properties":{"k":{"enum":["v"]}},"type":"object"}`; got != want {
		t.Fatalf("responseJsonSchema = %s, want %s", got, want)
	}
}
