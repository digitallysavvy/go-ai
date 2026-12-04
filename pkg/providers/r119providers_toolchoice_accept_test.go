package providers_test

// Round 119, verifier slice providers. Differential against TS: TS prepareTools
// of every provider accepts a tool choice of type auto / none / required, and a
// named tool whose name is in the tool list, and puts it on the wire. Contract:
// for every provider directory x language-model constructor x generate / stream
// x tool list x such a choice, the call is NOT refused before the request (the
// documented differences are an unknown type and a name no tool carries), and a
// restrictive choice reaches the wire (the body differs from the no-choice
// body) unless the provider has no tool choice on the wire. The same with a JSON
// response format next to the tools (the Anthropic JSON response tool filters
// the tools by the choice). R119_PROV_TC_TSV=<file> writes the table.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r119tcOut struct {
	r118provTCOut
	wire   string
	nTools int
}

type r119tcSet struct {
	name  string
	tools []types.Tool
	json  bool
}

func r119tcSets() []r119tcSet {
	fn := func(n string) types.Tool {
		return types.Tool{Name: n, Description: "d", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "string"}}}}
	}
	return []r119tcSet{
		{"one", []types.Tool{fn("t1")}, false},
		{"two", []types.Tool{fn("t1"), fn("t2")}, false},
		{"three-camel", []types.Tool{fn("get_weather"), fn("t1"), fn("Tool-3.x")}, false},
		{"two+json", []types.Tool{fn("t1"), fn("t2")}, true},
	}
}

type r119tcChoice struct {
	name string
	tc   types.ToolChoice
	// restrictive: must reach the wire
	restrictive bool
}

func r119tcChoices() []r119tcChoice {
	return []r119tcChoice{
		{"auto", types.ToolChoice{Type: types.ToolChoiceAuto}, false},
		{"none", types.ToolChoice{Type: types.ToolChoiceNone}, true},
		{"required", types.ToolChoice{Type: types.ToolChoiceRequired}, true},
		{"tool-t1", types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "t1"}, true},
		{"tool-t2", types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "t2"}, true},
		{"tool-get_weather", types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "get_weather"}, true},
		{"tool-Tool-3.x", types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "Tool-3.x"}, true},
		{"auto-stray-name", types.ToolChoice{Type: types.ToolChoiceAuto, ToolName: "t1"}, false},
		{"none-stray-name", types.ToolChoice{Type: types.ToolChoiceNone, ToolName: "zzz"}, true},
	}
}

func r119tcRun(rig *r116rig, lm provider.LanguageModel, set r119tcSet, tc *types.ToolChoice, stream bool) (o r119tcOut) {
	rig.srv.mu.Lock()
	rig.srv.reqs = nil
	rig.srv.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}, Tools: set.tools}
	if set.json {
		opts.ResponseFormat = &provider.ResponseFormat{Type: "json", Schema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"x": map[string]interface{}{"type": "string"}}}}
	}
	if tc != nil {
		opts.ToolChoice = *tc
	}
	var err error
	pnc, hang := confGuard("tc119", 8*time.Second, func() {
		if stream {
			st, e := lm.DoStream(ctx, opts)
			if e != nil {
				err = e
				return
			}
			for i := 0; i < 200; i++ {
				ch, nerr := st.Next()
				if nerr != nil || ch == nil {
					break
				}
				o.warns += len(ch.Warnings)
			}
			_ = st.Close()
			return
		}
		res, e := lm.DoGenerate(ctx, opts)
		err = e
		if res != nil {
			o.warns = len(res.Warnings)
		}
	})
	if pnc != "" || hang != "" {
		o.err, o.errText = true, "PANIC/HANG "+pnc+hang
	} else if err != nil {
		o.err, o.errText = true, err.Error()
	}
	o.reqs = len(rig.srv.Requests())
	o.bodies = r116normBodies(confBodies(rig.srv.Requests()))
	o.wire, o.nTools = r119tcWireOf(rig.srv.Requests())
	return o
}

var r119tcKeyRe = regexp.MustCompile(`(?i)^(tool[_-]?choice|tool[_-]?config|function[_-]?calling[_-]?config|toolconfig)$`)

// r119tcWireOf returns the JSON of every tool-choice-like member of the first
// JSON request body, and the number of entries of its tools array.
func r119tcWireOf(reqs []confReq) (string, int) {
	var choice []string
	n := -1
	for _, r := range reqs {
		var v interface{}
		if json.Unmarshal(r.Body, &v) != nil {
			continue
		}
		var walk func(v interface{})
		walk = func(v interface{}) {
			switch x := v.(type) {
			case map[string]interface{}:
				for k, e := range x {
					if r119tcKeyRe.MatchString(k) {
						b, _ := json.Marshal(e)
						choice = append(choice, k+"="+string(b))
					}
					if strings.EqualFold(k, "tools") {
						if a, ok := e.([]interface{}); ok && n < 0 {
							n = len(a)
						}
					}
					walk(e)
				}
			case []interface{}:
				for _, e := range x {
					walk(e)
				}
			}
		}
		walk(v)
		break
	}
	sort.Strings(choice)
	return strings.Join(choice, ";"), n
}

func TestR119providersToolChoiceAcceptance(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider")
	}
	var table, bad []string
	cells := 0
	for _, dir := range confRegistryDirs(t) {
		if _, ok := confProviderCtors[dir]; !ok {
			continue
		}
		rig, err := r116newRig(dir)
		if err != nil {
			continue
		}
		type namedModel struct {
			ctor string
			lm   provider.LanguageModel
		}
		var models []namedModel
		lmType := reflect.TypeOf((*provider.LanguageModel)(nil)).Elem()
		pt := reflect.TypeOf(rig.p)
		for i := 0; i < pt.NumMethod(); i++ {
			mt := pt.Method(i)
			ft := mt.Type
			if ft.NumIn() != 2 || ft.In(1).Kind() != reflect.String || ft.NumOut() != 2 || !ft.Out(0).Implements(lmType) {
				continue
			}
			ctor := mt.Name
			func() {
				defer func() { _ = recover() }()
				out := reflect.ValueOf(rig.p).Method(i).Call([]reflect.Value{reflect.ValueOf("m")})
				if lm, _ := out[0].Interface().(provider.LanguageModel); lm != nil && !confIsNil(lm) && out[1].IsNil() {
					models = append(models, namedModel{ctor, lm})
				}
			}()
		}
		for _, nm := range models {
			if r118provTCNoToolCtor[nm.ctor] {
				continue
			}
			for _, stream := range []bool{false, true} {
				mode := nm.ctor + "/generate"
				if stream {
					mode = nm.ctor + "/stream"
				}
				for _, set := range r119tcSets() {
					base := r119tcRun(rig, nm.lm, set, nil, stream)
					if base.reqs == 0 {
						continue
					}
					for _, ch := range r119tcChoices() {
						tc := ch.tc
						if tc.Type == types.ToolChoiceTool && !r119tcHasTool(set, tc.ToolName) {
							continue // a name no tool carries: the documented difference
						}
						got := r119tcRun(rig, nm.lm, set, &tc, stream)
						cells++
						outcome := "wire-differs"
						switch {
						case strings.HasPrefix(got.errText, "PANIC/HANG"):
							outcome = got.errText
						case got.err && got.reqs == 0:
							outcome = "REFUSED-zero-requests: " + got.errText
						case got.bodies == base.bodies && got.warns > 0:
							outcome = "warning"
						case got.bodies == base.bodies:
							outcome = "same-wire"
						}
						row := fmt.Sprintf("%s\t%s\t%s\t%s\t%s", dir, mode, set.name, ch.name, outcome)
						table = append(table, row)
						switch {
						case strings.HasPrefix(outcome, "PANIC"), strings.HasPrefix(outcome, "REFUSED"):
							bad = append(bad, row)
						case outcome == "same-wire" && ch.restrictive && !r118provTCNoChoiceProvider[dir]:
							switch {
							case set.json && ch.name == "required":
								// the JSON response tool already forces a tool call (TS: required)
							case strings.HasPrefix(nm.ctor, "Interactions") && !stream:
								// agent models carry no tool choice; the warning is on the stream rows
							default:
								bad = append(bad, row)
							}
						case tc.Type == types.ToolChoiceTool && outcome == "wire-differs" && !r119tcNamesTool(got, base, tc.ToolName):
							switch {
							case dir == "cohere" && len(set.tools) == 1:
								// TS cohere: tool_choice REQUIRED and the tool list cut to the named tool: a no-op for one tool
							case dir == "subquadratic":
								// TS subquadratic: a named choice is sent as `auto` with an unsupported warning
							default:
								bad = append(bad, row+"\tWIRE: "+got.wire)
							}
						}
					}
				}
			}
		}
		rig.stop()
	}
	sort.Strings(table)
	sort.Strings(bad)
	if out := os.Getenv("R119_PROV_TC_TSV"); out != "" {
		_ = os.WriteFile(out, []byte(strings.Join(table, "\n")+"\n"), 0o644)
	}
	t.Logf("%d cells, %d flagged", cells, len(bad))
	if len(bad) > 0 {
		t.Errorf("%d flagged:\n%s", len(bad), strings.Join(bad[:min(len(bad), 80)], "\n"))
	}
}

func r119tcHasTool(set r119tcSet, name string) bool {
	for _, t := range set.tools {
		if t.Name == name {
			return true
		}
	}
	return false
}

// r119tcNamesTool: a named choice reaches the wire as that name in a tool choice
// member, or as a tool list cut down to that tool (mistral, cohere: TS forces
// `any` / REQUIRED and sends only the named tool).
func r119tcNamesTool(got, base r119tcOut, name string) bool {
	if strings.Contains(got.wire, `"`+name+`"`) {
		return true
	}
	return got.nTools >= 0 && got.nTools < base.nTools
}
