package anthropic

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// r107integDirectStructuredOutput calls DoGenerate with a documented
// ResponseFormat.Schema value (a schema.Schema) whose map contains itself.
// The request goes through the native structured-output path, which hands
// the schema to tool.SanitizeAnthropicSchema.
func r107integDirectStructuredOutput() error {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"{}"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	defer srv.Close()
	m := map[string]interface{}{"type": "object"}
	m["properties"] = map[string]interface{}{"a": m}
	lm, err := New(Config{APIKey: "test", BaseURL: srv.URL}).LanguageModel("claude-sonnet-4-5")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err = lm.DoGenerate(ctx, &provider.GenerateOptions{
		Prompt:         types.Prompt{Text: "hello"},
		ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: schema.NewSimpleJSONSchema(m)},
	})
	return err
}

func TestR107integProbeChild(t *testing.T) {
	if os.Getenv("R107INTEG_PROBE") == "" {
		t.Skip("child only")
	}
	err := r107integDirectStructuredOutput()
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("DoGenerate error = %v, want the request encoding to report the cycle", err)
	}
}

// Round 107 item 1: a cyclic map behind a schema.Schema on the documented
// ResponseFormat.Schema of a direct DoGenerate call overflowed the stack
// (fatal) in SanitizeAnthropicSchema at 903b629e9; v0.5.2 sent it as {}.
// The fatal overflow cannot be recovered, so the probe runs in a child.
func TestR107integDirectStructuredOutputCyclicSchemaIsAnError(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestR107integProbeChild$")
	cmd.Env = append(os.Environ(), "R107INTEG_PROBE=1")
	// procgroup stops the probe at the deadline while it is provably
	// unreaped (no handle kill racing the reap; kill-audit-2).
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	err := procgroup.Run(ctx, cmd, 5*time.Second)
	out := buf.Bytes()
	if ctx.Err() != nil {
		t.Fatal("probe did not finish")
	}
	if err != nil {
		if strings.Contains(string(out), "stack overflow") {
			t.Fatal("DoGenerate overflowed the stack on a cyclic structured-output schema")
		}
		t.Fatalf("probe failed: %v\n%s", err, out)
	}
}
