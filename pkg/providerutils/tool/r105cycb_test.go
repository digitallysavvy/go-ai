package tool

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

func r105cycbMap() map[string]interface{} {
	m := map[string]interface{}{}
	m["self"] = m
	return m
}

// r105cycbMap2 holds itself twice: a walk guarded by a depth cap alone visits
// 2^cap nodes.
func r105cycbMap2() map[string]interface{} {
	m := map[string]interface{}{}
	m["a"] = m
	m["b"] = m
	return m
}

func r105cycbSlice() []interface{} {
	s := make([]interface{}, 1)
	s[0] = s
	return s
}

var _ = r105cycbMap
var _ = r105cycbMap2
var _ = r105cycbSlice

var r105cycbProbes = map[string]func(){
	"SanitizeAnthropicSchema":      func() { _ = SanitizeAnthropicSchema(r105cycbMap()) },
	"SanitizeAnthropicSchema2":     func() { _ = SanitizeAnthropicSchema(r105cycbMap2()) },
	"SanitizeAnthropicSchemaSlice": func() { _ = SanitizeAnthropicSchema(r105cycbSlice()) },
	"SanitizeAnthropicSchemaNested": func() {
		_ = SanitizeAnthropicSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"p": r105cycbMap2()}})
	},
	"formatAnthropicConstraintValue":      func() { _ = formatAnthropicConstraintValue(r105cycbMap2()) },
	"formatAnthropicConstraintValueSlice": func() { _ = formatAnthropicConstraintValue(r105cycbSlice()) },
}

// TestR105cycbProbeChild runs one probe in a child process; alone it does nothing.
func TestR105cycbProbeChild(t *testing.T) {
	name := os.Getenv("R105CYCB_PROBE")
	if name == "" {
		t.Skip("child of TestR105cycbNoStackOverflow")
	}
	debug.SetMaxStack(8 << 20)
	r105cycbProbes[name]()
}

// TestR105cycbNoStackOverflow feeds each caller-reachable recursive walker a
// self-referencing value; a fatal stack overflow cannot be recovered, so each
// probe runs in its own process.
func TestR105cycbNoStackOverflow(t *testing.T) {
	for name := range r105cycbProbes {
		name := name
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestR105cycbProbeChild$")
			cmd.Env = append(os.Environ(), "R105CYCB_PROBE="+name)
			var buf bytes.Buffer
			cmd.Stdout, cmd.Stderr = &buf, &buf
			err := cmd.Run()
			if ctx.Err() != nil {
				t.Fatalf("%s: did not finish on a self-referencing value", name)
			}
			if err != nil && (strings.Contains(buf.String(), "stack overflow") || strings.Contains(buf.String(), "goroutine stack exceeds")) {
				t.Fatalf("%s: fatal stack overflow on a self-referencing value", name)
			}
		})
	}
}

func TestR105cycbSanitizeAnthropicSchemaAcyclicUnchanged(t *testing.T) {
	in := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"n": map[string]interface{}{"type": "integer", "minimum": 1.0}}}
	if got := SanitizeAnthropicSchema(in); got == nil {
		t.Fatal("nil")
	}
	if out, ok := SanitizeAnthropicSchema(r105cycbMap()).(map[string]interface{}); !ok || out["self"] == nil {
		t.Fatalf("a schema that contains itself is handed back as it is: %v", out)
	}
}

func TestR105cycbFormatConstraintValueAcyclicUnchanged(t *testing.T) {
	if got := formatAnthropicConstraintValue(map[string]interface{}{"a": 1.0}); got != `{"a":1}` {
		t.Fatalf("got %q", got)
	}
}
