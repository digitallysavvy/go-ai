package prompt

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
	"anthropicJSONShaped":      func() { _ = anthropicJSONShaped(r105cycbMap()) },
	"anthropicJSONShaped2":     func() { _ = anthropicJSONShaped(r105cycbMap2()) },
	"anthropicJSONShapedSlice": func() { _ = anthropicJSONShaped(r105cycbSlice()) },
	"anthropicNamespace":       func() { _ = anthropicNamespace(map[string]interface{}{"anthropic": r105cycbMap2()}, "anthropic") },
	"mergeProviderOptionsDeep": func() {
		_ = mergeProviderOptionsDeep(map[string]interface{}{"a": r105cycbMap()}, map[string]interface{}{"a": r105cycbMap()})
	},
	"mergeProviderOptionsDeep2": func() {
		_ = mergeProviderOptionsDeep(map[string]interface{}{"a": r105cycbMap2()}, map[string]interface{}{"a": r105cycbMap2()})
	},
	"containsJSONSchemaReference":      func() { _ = containsJSONSchemaReference(r105cycbMap2()) },
	"containsJSONSchemaReferenceSlice": func() { _ = containsJSONSchemaReference(r105cycbSlice()) },
	"serializeFunctionResponseContent": func() { _ = serializeFunctionResponseContent(r105cycbMap2()) },
	"stringOpt":                        func() { _ = stringOpt(map[string]interface{}{"k": r105cycbMap()}, "k") },
	"optStringPresent":                 func() { _, _ = optStringPresent(map[string]interface{}{"k": r105cycbMap2()}, "k") },
	"googleJSONText":                   func() { _ = googleJSONText(r105cycbMap2()) },
	"jsonStringify":                    func() { _ = jsonStringify(r105cycbMap2()) },
	"jsonStringifySlice":               func() { _ = jsonStringify(r105cycbSlice()) },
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

func TestR105cycbAnthropicJSONShapedAcyclicUnchanged(t *testing.T) {
	shared := map[string]interface{}{"k": []interface{}{"v", 1.0, nil, true}}
	if !anthropicJSONShaped(map[string]interface{}{"a": shared, "b": shared}) {
		t.Fatal("a value shared twice without a cycle is JSON-shaped")
	}
	if anthropicJSONShaped(map[string]interface{}{"a": 1}) {
		t.Fatal("an int member is not JSON-shaped")
	}
	if anthropicJSONShaped(r105cycbMap()) || anthropicJSONShaped(r105cycbSlice()) {
		t.Fatal("a value that contains itself is not JSON-shaped")
	}
}

func TestR105cycbMergeProviderOptionsSharedAndCycle(t *testing.T) {
	shared := map[string]interface{}{"x": 1.0}
	got := mergeProviderOptionsDeep(
		map[string]interface{}{"a": map[string]interface{}{"y": 2.0}, "b": map[string]interface{}{"y": 2.0}},
		map[string]interface{}{"a": shared, "b": shared})
	for _, k := range []string{"a", "b"} {
		m, _ := got[k].(map[string]interface{})
		if m["x"] != 1.0 || m["y"] != 2.0 {
			t.Fatalf("%s: %v", k, got[k])
		}
	}
	got = mergeProviderOptionsDeep(map[string]interface{}{"self": r105cycbMap()}, r105cycbMap())
	if _, ok := got["self"]; !ok {
		t.Fatal("override member lost")
	}
}

func TestR105cycbContainsJSONSchemaReference(t *testing.T) {
	if !containsJSONSchemaReference(map[string]interface{}{"a": []interface{}{map[string]interface{}{"$ref": "x"}}}) {
		t.Fatal("$ref not found")
	}
	if containsJSONSchemaReference(map[string]interface{}{"a": []interface{}{1.0}}) {
		t.Fatal("no $ref expected")
	}
	if !containsJSONSchemaReference(r105cycbMap()) {
		t.Fatal("a value that contains itself reads as stringify-me")
	}
}

func TestR105cycbFallbackTextAcyclicUnchanged(t *testing.T) {
	if got := stringOpt(map[string]interface{}{"k": 3.0}, "k"); got != "3" {
		t.Fatalf("got %q", got)
	}
	if got := jsonStringify(map[string]interface{}{"a": 1.0}); got != `{"a":1}` {
		t.Fatalf("got %q", got)
	}
	if got := jsonStringify(r105cycbMap()); !strings.Contains(got, "circular") {
		t.Fatalf("got %q", got)
	}
}
