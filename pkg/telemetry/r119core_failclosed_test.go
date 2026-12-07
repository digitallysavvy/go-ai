package telemetry

// Round 119 core: nothing unredacted is emitted when a caller's marshaler or
// error method faults (panic, runtime.Goexit, error return). A faulty value
// is placed at every slot of a body that also carries credentials at
// credential positions; whichever way the walk copes (replace the value,
// replace the body), the credentials must not be in the output.

import (
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

const r119fcSecret = "r119-SECRET-0123456789abcdef"

type r119fcKind int

const (
	r119fcPanic r119fcKind = iota
	r119fcGoexit
	r119fcErr
)

type r119fcValue struct {
	Kind   r119fcKind
	Hidden string
}

func (v r119fcValue) MarshalJSON() ([]byte, error) {
	switch v.Kind {
	case r119fcPanic:
		panic("r119 marshal panic " + v.Hidden)
	case r119fcGoexit:
		runtime.Goexit()
	}
	return nil, errors.New("r119 marshal error " + v.Hidden)
}

type r119fcErrType struct{ kind r119fcKind }

func (e r119fcErrType) Error() string { return "r119 error" }
func (e r119fcErrType) Unwrap() error {
	switch e.kind {
	case r119fcPanic:
		panic("r119 unwrap panic")
	case r119fcGoexit:
		runtime.Goexit()
	}
	return nil
}

type r119fcHolder struct {
	Faulty r119fcValue
	Plain  string
}

func TestR119coreRedactionFailsClosedOnFaultingMarshalers(t *testing.T) {
	cases := 0
	for _, kind := range []r119fcKind{r119fcPanic, r119fcGoexit, r119fcErr} {
		faulty := r119fcValue{Kind: kind, Hidden: r119fcSecret + "-hidden"}
		slots := map[string]func(root map[string]any){
			"root-key":        func(m map[string]any) { m["faulty"] = faulty },
			"root-ptr":        func(m map[string]any) { m["faulty"] = &faulty },
			"root-list":       func(m map[string]any) { m["faulty"] = []any{1, faulty} },
			"root-nested-map": func(m map[string]any) { m["faulty"] = map[string]any{"a": map[string]any{"b": faulty}} },
			"root-struct":     func(m map[string]any) { m["faulty"] = r119fcHolder{Faulty: faulty, Plain: "p"} },
			"tool-arg":        func(m map[string]any) { m["tools"].([]any)[0].(map[string]any)["x"] = faulty },
			"tool-headers": func(m map[string]any) {
				m["tools"].([]any)[0].(map[string]any)["headers"] = map[string]any{"X-Key": faulty}
			},
			"tool-auth":       func(m map[string]any) { m["tools"].([]any)[0].(map[string]any)["authorization"] = faulty },
			"providerOptions": func(m map[string]any) { m["providerOptions"].(map[string]any)["z"] = faulty },
			"providerOptions-k": func(m map[string]any) {
				m["providerOptions"] = map[string]any{"openai": map[string]any{"user": "u", "z": faulty}}
			},
			"second-tool": func(m map[string]any) {
				m["tools"] = append(m["tools"].([]any), map[string]any{"type": "mcp", "y": faulty})
			},
		}
		for name, place := range slots {
			for _, asText := range []bool{false, true} {
				root := map[string]any{
					"model":           "m",
					"tools":           []any{map[string]any{"type": "mcp", "server_label": "docs", "server_url": "https://m.example", "authorization": r119fcSecret, "headers": map[string]any{"X-Key": r119fcSecret}}},
					"providerOptions": map[string]any{"openai": map[string]any{"user": "u"}},
				}
				place(root)
				var body any = root
				_ = asText
				out, _ := redactBody(body)
				text := fmt.Sprintf("%+v", out)
				cases++
				if strings.Contains(text, r119fcSecret) {
					t.Errorf("kind %d slot %s: a credential is in the output: %.200s", kind, name, text)
				}
				// the same body inside an event next to a faulting error method:
				// the unreadable error is replaced by the placeholder
				ev := &r119diffEvent{Name: "e", Error: r119fcErrType{kind}, Body: root}
				rv, ch := redactAnyValue(reflect.ValueOf(ev))
				cases++
				if kind != r119fcErr {
					if !ch {
						t.Errorf("kind %d slot %s (event): an error whose Unwrap faults was left in the event", kind, name)
					} else if got := rv.Interface().(*r119diffEvent).Error.Error(); got != filteredErrorText {
						t.Errorf("kind %d slot %s (event): error = %q, want the placeholder", kind, name, got)
					}
				}
			}
		}
	}
	t.Logf("%d cases", cases)
}
