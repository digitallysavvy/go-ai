package telemetry

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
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
	"toolErrorText":                  func() { _ = toolErrorText(types.ToolErrorContent{Error: r105cycMap2()}) },
	"toolErrorTextSlice":             func() { _ = toolErrorText(types.ToolErrorContent{Error: r105cycSlice()}) },
	"legacyV4ToolError":              func() { _ = legacyV4ToolError(types.ToolErrorContent{Error: r105cycMap2()}) },
	"legacyV4ToolErrorSlice":         func() { _ = legacyV4ToolError(types.ToolErrorContent{Error: r105cycSlice()}) },
	"runtimeContextAccumulator":      func() { a := &runtimeContextAccumulator{index: map[string]int{}}; a.add("ctx", r105cycMap()) },
	"runtimeContextAccumulator2":     func() { a := &runtimeContextAccumulator{index: map[string]int{}}; a.add("ctx", r105cycMap2()) },
	"runtimeContextAccumulatorSlice": func() { a := &runtimeContextAccumulator{index: map[string]int{}}; a.add("ctx", r105cycSlice()) },
	"getProviderUsageAttributes":     func() { _ = getProviderUsageAttributes(r105cycMap(), "usage") },
	"getProviderUsageAttributes2":    func() { _ = getProviderUsageAttributes(r105cycMap2(), "usage") },
	"legacyMergeObjects":             func() { _ = legacyMergeObjects(r105cycMap(), r105cycMap()) },
	"redactByokValue":                func() { _ = redactByokValue(r105cycMap()) },
	"redactByokValue2":               func() { _ = redactByokValue(r105cycMap2()) },
	"redactByokValueSlice":           func() { _ = redactByokValue(r105cycSlice()) },
	"redactBody": func() {
		_, _ = redactBody(map[string]interface{}{"providerOptions": map[string]interface{}{"gateway": map[string]interface{}{"byok": r105cycMap()}}})
	},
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
