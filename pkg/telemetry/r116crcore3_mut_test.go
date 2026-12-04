package telemetry

import (
	"reflect"
	"strings"
	"testing"
	"unsafe"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116 crcore3, mutation survivors of redact_tree.go (each test names the
// mutant it kills).

func r116c3cyc() map[string]any {
	m := map[string]any{"k": 1}
	m["self"] = m
	return m
}

// applyAction:3 and redactLeaves:2 (`len(x.dup) > 0` -> `> 1`): one duplicate
// key whose last value is already the placeholder: the first (secret) value
// is dropped by the rewrite, and the rewrite must happen.
func TestR116crcore3DuplicateKeyIsAChange(t *testing.T) {
	for name, body := range map[string]string{
		"mcp headers (members rule)": `{"tools":[{"type":"mcp","headers":{"X":"` + r115redactMarker + `","X":"[redacted]"}}]}`,
		"byok (leaves rule)":         `{"providerOptions":{"gateway":{"byok":{"a":"` + r115redactMarker + `","a":"[redacted]"}}}}`,
	} {
		out, ch := redactValue(body, scopeBody)
		if !ch || strings.Contains(out.(string), r115redactMarker) {
			t.Errorf("%s: changed=%v out=%v", name, ch, out)
		}
	}
}

// mayRedact:4 / :11 / :13 / :15 (empty input, `\u` at the start, truncated
// escape, escape at the very end) and readNode:1 / :5, decodeTree.
func TestR116crcore3PrefilterAndDecoderEdges(t *testing.T) {
	if !mayRedact(nil, false, `"x"`) {
		t.Error("empty input must be read (mayRedact)")
	}
	if !mayRedact([]byte("\\u0041"), false, `"x"`) {
		t.Error(`an escape at index 0 is a possible key spelling`)
	}
	if !mayRedact([]byte(`"\u00`), false, `"x"`) {
		t.Error("a truncated escape must be read")
	}
	if mayRedact([]byte("\"\\u003c"), false, `"x"`) {
		t.Error("an HTML escape at the end spells no key")
	}
	if _, ok := decodeTree(nil); ok {
		t.Error("empty input decoded")
	}
	if _, ok := decodeTree([]byte(`{"a":`)); ok {
		t.Error("truncated input decoded")
	}
	n := cycleguard.MaxDepth
	if _, ok := decodeTree([]byte(strings.Repeat("[", n) + strings.Repeat("]", n))); !ok {
		t.Error("MaxDepth nested lists must decode")
	}
	if _, ok := decodeTree([]byte(strings.Repeat("[", n+1) + strings.Repeat("]", n+1))); ok {
		t.Error("MaxDepth+1 nested lists must not decode")
	}
}

// redactStringB:1: the placeholder is not read as a text (it would come back
// as the quoted JSON string: a change).
func TestR116crcore3PlaceholderIsNotText(t *testing.T) {
	if out, ch := redactString(redactedToolValue, 0); ch || out != redactedToolValue {
		t.Errorf("placeholder read as a text: %q %v", out, ch)
	}
}

// redactText:8 / :11 (layer 0 unreadable is quoted JSON) and :22 / :31 (a
// cut-off list with no object in it is not unreadable past layer 3, nor at a
// deeper layer).
func TestR116crcore3UnreadableText(t *testing.T) {
	if out, ch := redactText([]byte(`{"x":`), 0); !ch || string(out) != `"[redacted]"` {
		t.Errorf("layer 0 unreadable object: %q %v", out, ch)
	}
	if out, ch := redactText([]byte(`{"x":`), 1); !ch || string(out) != `[redacted]` {
		t.Errorf("layer 1 unreadable object: %q %v", out, ch)
	}
	if out, ch := redactText([]byte(`[1,`), 0); !ch || string(out) != `"[redacted]"` {
		t.Errorf("layer 0 cut-off list: %q %v", out, ch)
	}
	if out, ch := redactText([]byte(`[1,`), 1); ch || string(out) != `[1,` {
		t.Errorf("layer 1 cut-off list without an object: %q %v", out, ch)
	}
	if out, ch := redactText([]byte(`[1,`), maxStringUnwrap+1); ch || string(out) != `[1,` {
		t.Errorf("deep cut-off list without an object: %q %v", out, ch)
	}
}

// redactArgs:2: an unknown tool id leaves the args as they are, even when a
// member is unreadable (the lossy view must not replace them).
func TestR116crcore3UnknownToolArgsKept(t *testing.T) {
	args := r116c3cyc()
	out, ch := redactArgs("vendor.unknown", args, false)
	if ch {
		t.Errorf("args of an unknown tool were replaced: %v", out)
	}
}

// redactValue:12 (`&&` -> `||`): a lossy tools value is not walked for typed
// tools; the partial tree is the result (the readable neighbours stay).
func TestR116crcore3LossyToolsKeepNeighbours(t *testing.T) {
	out, ch := redactValue([]any{types.Tool{Name: "keepme-tool"}, r116c3cyc()}, scopeTools)
	list, ok := out.([]any)
	if !ch || !ok || len(list) != 2 {
		t.Fatalf("changed=%v out=%#v", ch, out)
	}
	if !strings.Contains(r116c3Dump(out), "keepme-tool") {
		t.Errorf("readable neighbour lost: %s", r116c3Dump(out))
	}
}

// redactValue:17: a tool list the Go walk cannot finish (a cycle through an
// unexported field, invisible to the JSON view) is replaced whole, never left
// with the credentials the walk did not reach.
type r116c3node struct {
	Name string
	next *r116c3node
}

func TestR116crcore3UnfinishedWalkReplacesTools(t *testing.T) {
	n := &r116c3node{Name: "n"}
	n.next = n
	out, ch := redactValue([]any{r116c3ToolShell(), n}, scopeTools)
	if !ch || out != redactedToolValue {
		t.Errorf("changed=%v out=%v", ch, out)
	}
}

// redactValue:31: a lossy LIST is read by the rules of its scope (tool
// definitions by id in the tools scope, bodies in the body scope).
func TestR116crcore3LossyListsUseTheirScope(t *testing.T) {
	defs := []any{map[string]any{"id": "openai.mcp", "args": map[string]any{"authorization": r115redactMarker}}, r116c3cyc()}
	if out, _ := redactValue(defs, scopeTools); strings.Contains(r116c3Dump(out), r115redactMarker) {
		t.Errorf("lossy tool definitions leaked: %s", r116c3Dump(out))
	}
	bodies := []any{map[string]any{"tools": []any{map[string]any{"type": "mcp", "authorization": r115redactMarker}}}, r116c3cyc()}
	if out, _ := redactValue(bodies, scopeBody); strings.Contains(r116c3Dump(out), r115redactMarker) {
		t.Errorf("lossy body list leaked: %s", r116c3Dump(out))
	}
}

type r116c3str string

// redactValue:33: a non-string value that encodes as a string is not read as a
// text outside the body scope.
func TestR116crcore3StringFormOutsideBodyScope(t *testing.T) {
	v := r116c3str(`{"providerOptions":{"gateway":{"byok":{"a":"x"}}}}`)
	if out, ch := redactValue(v, scopeOptions); ch {
		t.Errorf("options-scope string was read as a body: %v", out)
	}
}

// toolItem:6: the wire rules of a `type` apply to a body tool only, never to a
// tool definition of the tools scope.
func TestR116crcore3DefinitionTypeIsNotAWireType(t *testing.T) {
	defs := []any{map[string]any{"type": "mcp", "name": "n", "authorization": "keepme-value"}}
	if out, ch := redactValue(defs, scopeTools); ch {
		t.Errorf("a definition's own members were redacted by its type: %v", out)
	}
}

// redactValue:33 (rewritten): a non-string value that encodes as a string is not
// read as a text outside the body scope, even when its encoding holds an escape
// the pre-filter must read (a control character).
func TestR116crcore3StringFormWithEscapeOutsideBodyScope(t *testing.T) {
	v := r116c3str(`{"a":1}` + "\x0b")
	if out, ch := redactValue(v, scopeOptions); ch {
		t.Errorf("options-scope string was read as a text: %v", out)
	}
}

// toolItem:6 (rewritten): a definition with a `type` and an `args` member but no
// id is not read by the wire rules of its type.
func TestR116crcore3DefinitionWithArgsAndTypeIsNotAWireTool(t *testing.T) {
	defs := []any{map[string]any{"type": "mcp", "name": "n", "authorization": "keepme-value", "args": map[string]any{"x": 1}}}
	if out, ch := redactValue(defs, scopeTools); ch {
		t.Errorf("a definition's own members were redacted by its type: %v", out)
	}
}

// walkHiddenField:1 / hiddenKind:4 / :5: an unexported field that cannot hold a
// container (a scalar, a string, a func, a chan, a pointer word) is not a unit
// of work of the walk, and every container kind is.
func TestR116crcore3HiddenKinds(t *testing.T) {
	for _, k := range []reflect.Kind{reflect.Bool, reflect.Int, reflect.Uint8, reflect.Uintptr, reflect.Float64, reflect.Complex64, reflect.Complex128,
		reflect.String, reflect.Func, reflect.Chan, reflect.UnsafePointer} {
		if !hiddenKind(k) {
			t.Errorf("%v is not a hidden kind", k)
		}
	}
	for _, k := range []reflect.Kind{reflect.Struct, reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Array} {
		if hiddenKind(k) {
			t.Errorf("%v is a hidden kind", k)
		}
	}
	type scalars struct {
		a bool
		b int
		c complex128
		d string
		e func()
		f chan int
		g unsafe.Pointer
	}
	w := kindWalk{b: cycleguard.NewBudget(cycleguard.WorkLimit), path: cycleguard.New(),
		leaf: func(rv reflect.Value) (reflect.Value, bool, bool) { return rv, false, false }}
	w.walk(reflect.ValueOf(scalars{true, 1, 1i, "x", func() {}, nil, nil}))
	if got := w.b.Total(); got != 1 {
		t.Errorf("a struct of hidden scalars cost %d units, want 1", got)
	}
}
