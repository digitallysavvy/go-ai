package provider

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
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
	"pairValueLooksLikeToken": func() { _ = pairValueLooksLikeToken(r105cycbSlice(), cycleguard.New()) },
	"dropCredentialPairValues": func() {
		dropCredentialPairValues(map[string]interface{}{"name": "key", "value": r105cycbSlice()})
	},
	"decisionJSONValueNamedSlice": func() { _, _ = decisionJSONValue(r105cycbNamedSlice(), cycleguard.New()) },
	"decisionJSONValueNamedMap2":  func() { _, _ = decisionJSONValue(r105cycbNamedMap2(), cycleguard.New()) },
	"DecisionQuestionsJSON": func() {
		_ = DecisionQuestionsJSON(map[string]DecisionQuestion{"q": {Criteria: r105cycbNamedMap2()}})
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

type r105cycbList []interface{}
type r105cycbObj map[string]interface{}

func r105cycbNamedSlice() r105cycbList {
	s := make(r105cycbList, 1)
	s[0] = s
	return s
}

func r105cycbNamedMap2() r105cycbObj {
	m := r105cycbObj{}
	m["a"] = m
	m["b"] = m
	return m
}

func TestR105cycbPairValueLooksLikeToken(t *testing.T) {
	if !pairValueLooksLikeToken([]interface{}{"id", "abcdef123456"}, cycleguard.New()) {
		t.Fatal("a list holding a token is a token")
	}
	if pairValueLooksLikeToken([]interface{}{"id"}, cycleguard.New()) {
		t.Fatal("a plain word is a setting")
	}
	shared := []interface{}{"id"}
	if pairValueLooksLikeToken([]interface{}{shared, shared}, cycleguard.New()) {
		t.Fatal("a list shared twice without a cycle is read twice")
	}
	if !pairValueLooksLikeToken(r105cycbSlice(), cycleguard.New()) {
		t.Fatal("a list that cannot be read in full counts as a token (fail safe)")
	}
	out := map[string]interface{}{"name": "key", "value": r105cycbSlice()}
	dropCredentialPairValues(out)
	if _, kept := out["value"]; kept {
		t.Fatal("the value of a pair that cannot be read in full is dropped")
	}
}

func TestR105cycbDecisionJSONValue(t *testing.T) {
	got, ok := decisionJSONValue(r105cycbList{"a", r105cycbList{"b"}}, cycleguard.New())
	if !ok {
		t.Fatal("not converted")
	}
	if l, _ := got.([]interface{}); len(l) != 2 || l[0] != "a" {
		t.Fatalf("got %v", got)
	}
	shared := r105cycbList{"s"}
	got, _ = decisionJSONValue(r105cycbList{shared, shared}, cycleguard.New())
	if l, _ := got.([]interface{}); len(l) != 2 {
		t.Fatalf("got %v", got)
	}
}
