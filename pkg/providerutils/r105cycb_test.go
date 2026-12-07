package providerutils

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
	"StringifyOrdered":  func() { _ = StringifyOrdered(r105cycbMap(), nil) },
	"StringifyOrdered2": func() { _ = StringifyOrdered(r105cycbMap2(), nil) },
	"StringifyOrderedNest": func() {
		_ = StringifyOrdered(map[string]interface{}{"x": r105cycbMap2()}, map[string][]string{"": {"x"}})
	},
	"StringifyOrderedSlice": func() { _ = StringifyOrdered(r105cycbSlice(), nil) },
	"JSString":              func() { _ = JSString(r105cycbSlice()) },
	"JSStringNested":        func() { _ = JSString([]interface{}{r105cycbSlice(), "x"}) },
	"OrderedMapVals": func() {
		_, _ = OrderedMap{Keys: []string{"a"}, Vals: map[string]interface{}{"a": r105cycbMap2()}}.MarshalJSON()
	},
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

func TestR105cycbStringifyOrderedSharedValueStaysTwice(t *testing.T) {
	shared := map[string]interface{}{"k": "v"}
	got := StringifyOrdered(map[string]interface{}{"a": shared, "b": shared}, nil)
	if got != `{"a":{"k":"v"},"b":{"k":"v"}}` {
		t.Fatalf("got %s", got)
	}
	arr := []interface{}{1.0}
	got = StringifyOrdered(map[string]interface{}{"a": arr, "b": arr}, nil)
	if got != `{"a":[1],"b":[1]}` {
		t.Fatalf("got %s", got)
	}
}

func TestR105cycbStringifyOrderedCycleEnds(t *testing.T) {
	done := make(chan string, 1)
	go func() { done <- StringifyOrdered(r105cycbMap2(), nil) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("StringifyOrdered did not end on a map that holds itself twice")
	}
}

func TestR105cycbJSStringSharedArrayStaysTwice(t *testing.T) {
	arr := []interface{}{"x", "y"}
	if got := JSString([]interface{}{arr, arr}); got != "x,y,x,y" {
		t.Fatalf("got %q", got)
	}
}

func TestR105cycbJSStringCycleReadsEmpty(t *testing.T) {
	s := make([]interface{}, 2)
	s[0], s[1] = "a", s
	if got := JSString(s); got != "a," {
		t.Fatalf("got %q", got)
	}
}
