package schema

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

func r105cycMap() map[string]interface{} {
	m := map[string]interface{}{}
	m["self"] = m
	return m
}

// r105cycMap2 holds itself twice: a walk guarded by a depth cap alone visits
// 2^cap nodes.
func r105cycMap2() map[string]interface{} {
	m := map[string]interface{}{}
	m["a"] = m
	m["b"] = m
	return m
}

func r105cycSlice() []interface{} {
	s := make([]interface{}, 1)
	s[0] = s
	return s
}

var r105cycProbes = map[string]func(){
	"cloneJSONValue":         func() { cloneJSONValue(r105cycMap2()) },
	"cloneJSONValueSlice":    func() { cloneJSONValue(r105cycSlice()) },
	"JSONSchemaCyclicSchema": func() { _ = NewJSONSchema(r105cycMap()).JSONSchema() },
	"ValidateCyclicData": func() {
		_ = NewJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"self": map[string]interface{}{"$ref": "#"}}}).Validate(r105cycMap())
	},
	"ApplyDefaultsCyclicData": func() {
		_ = ApplyDefaults(r105cycMap(), NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"self": map[string]interface{}{"$ref": "#"}}}))
	},
	"ValidateCyclicSchema": func() {
		s := r105cycMap()
		s["properties"] = map[string]interface{}{"self": s}
		_ = NewJSONSchema(s).Validate(map[string]interface{}{"self": map[string]interface{}{}})
	},
	"normalizeForCanonicalKey":      func() { _, _ = canonicalUniqueItemsKey(r105cycMap2()) },
	"normalizeForCanonicalKeySlice": func() { _, _ = canonicalUniqueItemsKey(r105cycSlice()) },
}

// TestR105cycProbeChild runs one probe in a child process (see
// TestR105cycNoStackOverflow); alone it does nothing.
func TestR105cycProbeChild(t *testing.T) {
	name := os.Getenv("R105CYC_PROBE")
	if name == "" {
		t.Skip("child of TestR105cycNoStackOverflow")
	}
	debug.SetMaxStack(8 << 20)
	r105cycProbes[name]()
}

// TestR105cycNoStackOverflow feeds each caller-reachable recursive walker a
// self-referencing value; a fatal stack overflow cannot be recovered, so each
// probe runs in its own process.
func TestR105cycNoStackOverflow(t *testing.T) {
	for name := range r105cycProbes {
		name := name
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestR105cycProbeChild$")
			cmd.Env = append(os.Environ(), "R105CYC_PROBE="+name)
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
