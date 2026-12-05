package ai

// Round 117 core2: typed provider options on a provider-routed tool. The
// contract: a tool routed through a provider-type caller whose provider
// options cannot be read as a JSON object (cyclic, too large through its JSON
// form, not encodable) fails the call with an error and zero model requests,
// at every entry (ResolveToolCallerConfiguration, GenerateText, StreamText,
// and a PrepareStep that brings the tool); options that can be read, and tools
// not routed through a provider caller, never fail. Generated: option kinds x
// routing configurations x entry points.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r117c2OptS struct {
	A int `json:"a"`
}
type r117c2OptFn struct {
	F func()
	A int `json:"a"`
}
type r117c2OptCh struct {
	C chan int
	A int `json:"a"`
}
type r117c2OptNaN struct{ A float64 }
type r117c2BadMarshal struct{}

func (r117c2BadMarshal) MarshalJSON() ([]byte, error) { return nil, errors.New("no json") }

type r117c2PanicMarshal struct{}

func (r117c2PanicMarshal) MarshalJSON() ([]byte, error) { panic("marshal panic") }

type r117c2SelfPtr *r117c2SelfPtr
type r117c2OptMember struct{ M any }
type r117c2OptNode struct{ Next *r117c2OptNode }
type r117c2OptDAG struct{ A, B any }

type r117c2OptKind struct {
	name       string
	v          func() interface{}
	unreadable bool
}

func r117c2OptKinds() []r117c2OptKind {
	dagStruct := func() interface{} {
		var v any = r117c2OptS{1}
		for i := 0; i < 40; i++ {
			v = &r117c2OptDAG{v, v}
		}
		return v
	}
	dagMap := func() interface{} {
		var v any = map[string]any{"n": 1}
		for i := 0; i < 40; i++ {
			v = map[string]any{"a": v, "b": v}
		}
		return v
	}
	return []r117c2OptKind{
		{"nil", func() interface{} { return nil }, false},
		{"map", func() interface{} { return map[string]interface{}{"a": 1} }, false},
		{"typed-map", func() interface{} { return map[string]map[string]interface{}{"x": {"a": 1}} }, false},
		{"struct", func() interface{} { return r117c2OptS{1} }, false},
		{"ptr-struct", func() interface{} { return &r117c2OptS{1} }, false},
		{"nil-ptr-struct", func() interface{} { return (*r117c2OptS)(nil) }, false},
		{"struct-func-member", func() interface{} { return r117c2OptFn{F: func() {}, A: 1} }, false},
		{"struct-chan-member", func() interface{} { return r117c2OptCh{C: make(chan int), A: 1} }, false},
		{"string", func() interface{} { return "x" }, false},
		{"int", func() interface{} { return 5 }, false},
		{"dag-map", dagMap, true}, // a map is read as is, but the size check measures its JSON form
		{"bare-func", func() interface{} { return func() {} }, true},
		{"bare-chan", func() interface{} { return make(chan int) }, true},
		{"nan", func() interface{} { return r117c2OptNaN{math.NaN()} }, true},
		{"inf-member", func() interface{} { return r117c2OptMember{math.Inf(1)} }, true},
		{"marshal-panic", func() interface{} { return r117c2OptMember{r117c2PanicMarshal{}} }, true},
		{"marshal-error", func() interface{} { return r117c2OptMember{r117c2BadMarshal{}} }, true},
		{"self-pointer", func() interface{} { var p r117c2SelfPtr; p = &p; return p }, true},
		{"cyclic-map", func() interface{} { m := map[string]interface{}{}; m["self"] = m; return m }, true},
		{"cyclic-slice-in-map", func() interface{} {
			s := []interface{}{nil}
			s[0] = s
			return map[string]interface{}{"s": s}
		}, true},
		{"cyclic-struct", func() interface{} { n := &r117c2OptNode{}; n.Next = n; return n }, true},
		{"dag-struct", dagStruct, true},
	}
}

func r117c2Tools(opts interface{}, caller string) []types.Tool {
	callee := types.Tool{Name: "callee", Description: "d", Parameters: map[string]interface{}{"type": "object"}, ProviderOptions: opts}
	var def *types.ToolCallerDefinition
	switch caller {
	case "provider":
		def = &types.ToolCallerDefinition{Type: types.ToolCallerTypeProvider, PrepareProviderOptions: func(m map[string]interface{}) map[string]interface{} { return m }}
	case "local":
		def = &types.ToolCallerDefinition{Type: types.ToolCallerTypeLocal, Bind: func(ts []types.Tool) types.Tool {
			return types.Tool{Name: "caller", Description: "d", Parameters: map[string]interface{}{"type": "object"}}
		}}
	}
	return []types.Tool{
		callee,
		{Name: "caller", Description: "d", Parameters: map[string]interface{}{"type": "object"}, ExperimentalToolCaller: def},
	}
}

func TestR117core2RoutedProviderOptions(t *testing.T) {
	defer cycleguard.SetWorkLimitForTest(50000)() // a shared-value ladder is rejected in bounded work
	cases := 0
	for _, k := range r117c2OptKinds() {
		for _, routing := range []string{"provider", "local", "direct", "none"} {
			for _, entry := range []string{"Resolve", "GenerateText", "StreamText", "GenerateTextPrepareStep", "StreamTextPrepareStep"} {
				k, routing, entry := k, routing, entry
				t.Run(k.name+"/"+routing+"/"+entry, func(t *testing.T) {
					cases++
					callerKind := routing
					if routing == "direct" || routing == "none" {
						callerKind = "provider" // the caller exists, the callee is not routed through it
					}
					var callers ExperimentalToolCallers
					switch routing {
					case "provider", "local":
						callers = ExperimentalToolCallers{"callee": {"caller"}}
					case "direct":
						callers = ExperimentalToolCallers{"callee": {DirectToolCall}}
					}
					prepare := entry == "GenerateTextPrepareStep" || entry == "StreamTextPrepareStep"
					baseOpts, prepOpts := k.v(), interface{}(nil)
					if prepare {
						baseOpts, prepOpts = nil, k.v() // the unreadable options arrive with the prepared tools
					}
					tools := r117c2Tools(baseOpts, callerKind)
					var prepareStep func(context.Context, PrepareStepOptions) PrepareStepOptions
					if prepare {
						prepared := r117c2Tools(prepOpts, callerKind)
						prepareStep = func(_ context.Context, p PrepareStepOptions) PrepareStepOptions {
							p.Tools = prepared
							return p
						}
					}
					m := &r117c2Model{point: "none", ctx: context.Background()}
					var err error
					func() {
						defer func() {
							if r := recover(); r != nil {
								err = fmt.Errorf("panic: %v", r) // a panic at a synchronous entry is the caller's; still not a pass
							}
						}()
						switch entry {
						case "Resolve":
							_, err = ResolveToolCallerConfiguration(tools, callers)
						case "GenerateText", "GenerateTextPrepareStep":
							_, err = GenerateText(context.Background(), GenerateTextOptions{Model: m, Prompt: "p", Tools: tools, ExperimentalToolCallers: callers, PrepareStep: prepareStep})
						case "StreamText", "StreamTextPrepareStep":
							var r *StreamTextResult
							r, err = StreamText(context.Background(), StreamTextOptions{Model: m, Prompt: "p", Tools: tools, ExperimentalToolCallers: callers, PrepareStep: prepareStep})
							if err == nil {
								_, err = r.ReadAll()
								if err == nil {
									err = r.Err()
								}
							}
						}
					}()
					want := routing == "provider" && k.unreadable
					if (err != nil) != want {
						t.Fatalf("err=%v, want failure=%v", err, want)
					}
					if want && m.calls() != 0 {
						t.Fatalf("the model was called %d times before the failure", m.calls())
					}
					if !want && entry != "Resolve" && m.calls() == 0 {
						t.Fatalf("a readable call made no request")
					}
				})
			}
		}
	}
}
