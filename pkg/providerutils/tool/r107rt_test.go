package tool

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

func r107rtCyclicSchemaMap() map[string]interface{} {
	m := map[string]interface{}{"type": "object"}
	m["properties"] = map[string]interface{}{"a": m}
	return m
}

func r107rtProbes() map[string]func() interface{} {
	return map[string]func() interface{}{
		"validator": func() interface{} { return schema.NewJSONSchema(r107rtCyclicSchemaMap()) },
		"nested validator": func() interface{} {
			return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": schema.NewJSONSchema(r107rtCyclicSchemaMap())}}
		},
	}
}

func TestR107rtProbeChild(t *testing.T) {
	name := os.Getenv("R107RT_PROBE")
	if name == "" {
		t.Skip("child only")
	}
	in := r107rtProbes()[name]()
	if SanitizeAnthropicSchema(in) == nil {
		t.Fatal("nil")
	}
}

// A schema reached through a Validator whose map contains itself is handed
// back, not recursed into (a fatal stack overflow cannot be recovered, so
// each probe runs in its own process).
func TestR107rtSanitizeCyclicValidatorSchema(t *testing.T) {
	for name := range r107rtProbes() {
		cmd := exec.Command(os.Args[0], "-test.run=^TestR107rtProbeChild$")
		cmd.Env = append(os.Environ(), "R107RT_PROBE="+name)
		// procgroup stops the probe at the deadline while it is provably
		// unreaped (no handle kill racing the reap; kill-audit-2).
		var buf bytes.Buffer
		cmd.Stdout, cmd.Stderr = &buf, &buf
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		err := procgroup.Run(ctx, cmd, 5*time.Second)
		timedOut := ctx.Err() != nil
		cancel()
		out := buf.Bytes()
		if timedOut {
			t.Fatalf("%s: did not finish", name)
		}
		if err != nil && strings.Contains(string(out), "stack") {
			t.Fatalf("%s: stack overflow", name)
		}
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
	}
}
