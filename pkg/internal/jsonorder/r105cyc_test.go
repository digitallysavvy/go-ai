package jsonorder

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

func r105cycMap2() map[string]interface{} {
	m := map[string]interface{}{}
	m["a"] = m
	m["b"] = m
	return m
}
func r105cycSlice() []interface{} { s := make([]interface{}, 1); s[0] = s; return s }

var r105cycProbes = map[string]func(){
	"StringifyFromMapSlice":    func() { _ = Stringify(FromMap(map[string]interface{}{"a": r105cycSlice()})) },
	"StringifyFromMapMap":      func() { _ = Stringify(FromMap(map[string]interface{}{"a": r105cycMap2()})) },
	"StringifyFromMapMapSlice": func() { _ = Stringify(FromMap(map[string]interface{}{"a": r105cycSlice()})) },
	"StringifySlice":           func() { _ = Stringify(r105cycSlice()) },
	"PlainFromMapSlice":        func() { _ = Plain(FromMap(map[string]interface{}{"a": r105cycSlice()})) },
	"PlainMap2":                func() { _ = Plain(r105cycMap2()) },
	"PlainMapSlice":            func() { _ = Plain(r105cycSlice()) },
	"ToJSONValueSlice":         func() { _ = ToJSONValue(r105cycSlice()) },
	"ToJSONValueMap2":          func() { _ = ToJSONValue(r105cycMap2()) },
	"ToJSONValueMapSlice":      func() { _ = ToJSONValue(r105cycSlice()) },
	"HintedMap2":               func() { _, _ = Hinted{V: r105cycMap2()}.MarshalJSON() },
	"HintedMapSlice":           func() { _, _ = Hinted{V: r105cycSlice()}.MarshalJSON() },
}

func TestR105cycProbeChild(t *testing.T) {
	name := os.Getenv("R105CYC_PROBE")
	if name == "" {
		t.Skip("child")
	}
	debug.SetMaxStack(8 << 20)
	r105cycProbes[name]()
}

func TestR105cycNoStackOverflow(t *testing.T) {
	for name := range r105cycProbes {
		name := name
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestR105cycProbeChild$")
			cmd.Env = append(os.Environ(), "R105CYC_PROBE="+name)
			var buf bytes.Buffer
			cmd.Stdout, cmd.Stderr = &buf, &buf
			err := cmd.Run()
			if ctx.Err() != nil {
				t.Fatalf("%s: did not finish on a self-referencing value", name)
			}
			if err != nil && strings.Contains(buf.String(), "stack") {
				t.Fatalf("%s: fatal stack overflow on a self-referencing value", name)
			}
		})
	}
}

func TestR105cycStringifyAndPlainOfCyclesAndSharing(t *testing.T) {
	s := r105cycSlice()
	if got := Stringify(s); got != "[null]" {
		t.Fatalf("Stringify(cyclic slice) = %s, want [null]", got)
	}
	shared := []interface{}{1.0}
	if got := Stringify(map[string]interface{}{"k": 1}); got == "" {
		t.Fatal("empty")
	}
	o := New()
	o.Set("a", shared)
	o.Set("b", shared)
	if got := Stringify(o); got != `{"a":[1],"b":[1]}` {
		t.Fatalf("a value shared twice = %s", got)
	}
	plain, ok := Plain(o).(map[string]interface{})
	if !ok || len(plain) != 2 {
		t.Fatalf("Plain(shared) = %#v", Plain(o))
	}
	cyc := New()
	cyc.Set("self", cyc)
	if got := Stringify(cyc); got != `{"self":null}` {
		t.Fatalf("Stringify(cyclic object) = %s", got)
	}
	p := Plain(cyc).(map[string]interface{})
	if p["self"] != cyc {
		t.Fatalf("Plain(cyclic object) did not keep the repeating member as it is: %#v", p["self"])
	}
}
