package providers_test

// Round 117, providers slice, item 3: tool restriction shapes x providers.
//
// For every provider directory with a language model, the core ToolChoice
// shapes (none, required, a named tool, an unknown name, an empty name, an
// unknown type) are sent with two function tools. The oracle: a request with
// a restriction the caller wrote must not equal the request without any tool
// choice, unless the call errors (zero requests) or reports a warning.
// R117_TOOLCHOICE_TSV=<file> writes every row that violates it.

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r117tcShape struct {
	name string
	tc   types.ToolChoice
}

func r117tcShapes() []r117tcShape {
	return []r117tcShape{
		{"none", types.ToolChoice{Type: types.ToolChoiceNone}},
		{"required", types.ToolChoice{Type: types.ToolChoiceRequired}},
		{"tool-t1", types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "t1"}},
		{"tool-unknown-name", types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "zzz"}},
		{"tool-empty-name", types.ToolChoice{Type: types.ToolChoiceTool, ToolName: ""}},
		{"bogus-type", types.ToolChoice{Type: "bogus"}},
	}
}

func r117tcRun(rig *r116rig, m provider.LanguageModel, tc types.ToolChoice, stream bool) (reqs int, bodies string, warns int, err error) {
	rig.srv.mu.Lock()
	rig.srv.reqs = nil
	rig.srv.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	tools := []types.Tool{
		{Name: "t1", Description: "d", Parameters: map[string]interface{}{"type": "object"}},
		{Name: "t2", Description: "d", Parameters: map[string]interface{}{"type": "object"}},
	}
	opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}, Tools: tools, ToolChoice: tc}
	pnc, hang := confGuard("tc", 8*time.Second, func() {
		if stream {
			st, e := m.DoStream(ctx, opts)
			if e != nil {
				err = e
				return
			}
			for i := 0; i < 200; i++ {
				ch, nerr := st.Next()
				if nerr != nil || ch == nil {
					break
				}
				warns += len(ch.Warnings)
			}
			_ = st.Close()
			return
		}
		res, e := m.DoGenerate(ctx, opts)
		err = e
		if res != nil {
			warns = len(res.Warnings)
		}
	})
	if pnc != "" || hang != "" {
		err = fmt.Errorf("PANIC/HANG %s %s", pnc, hang)
	}
	reqs = len(rig.srv.Requests())
	bodies = r116normBodies(confBodies(rig.srv.Requests()))
	return
}

func TestR117providersToolChoiceShapes(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider")
	}
	var rows []string
	checked := 0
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
		for _, ctor := range []string{"LanguageModel", "ChatModel", "ResponsesModel", "Interactions", "AnthropicModel", "DeepSeekModel"} {
			mt := reflect.ValueOf(rig.p).MethodByName(ctor)
			if !mt.IsValid() || mt.Type().NumIn() != 1 {
				continue
			}
			func() {
				defer func() { _ = recover() }()
				out := mt.Call([]reflect.Value{reflect.ValueOf("m")})
				if lm, _ := out[0].Interface().(provider.LanguageModel); lm != nil && (len(out) < 2 || out[1].IsNil()) {
					models = append(models, namedModel{ctor, lm})
				}
			}()
		}
		for _, nm := range models {
			lm := nm.lm
			for _, stream := range []bool{false, true} {
				breqs, base, _, _ := r117tcRun(rig, lm, types.ToolChoice{}, stream)
				if breqs == 0 {
					continue
				}
				for _, sh := range r117tcShapes() {
					checked++
					reqs, bodies, warns, err := r117tcRun(rig, lm, sh.tc, stream)
					mode := nm.ctor + "/generate"
					if stream {
						mode = nm.ctor + "/stream"
					}
					switch {
					case err != nil && reqs == 0:
					case reqs == 0:
						rows = append(rows, fmt.Sprintf("%s\t%s\t%s\tno request and no error", dir, mode, sh.name))
					case warns > 0:
					case bodies == base && r117tcAccepted(dir, sh.name) != "":
					case bodies == base:
						rows = append(rows, fmt.Sprintf("%s\t%s\t%s\tIDENTICAL to no tool choice, no warning", dir, mode, sh.name))
					}
				}
			}
		}
		rig.stop()
	}
	sort.Strings(rows)
	if out := os.Getenv("R117_TOOLCHOICE_TSV"); out != "" {
		_ = os.WriteFile(out, []byte(strings.Join(rows, "\n")+"\n"), 0o644)
	}
	t.Logf("%d shapes checked, %d rows", checked, len(rows))
	if len(rows) > 0 {
		t.Errorf("%d violations; first: %s", len(rows), rows[0])
	}
}

// r117tcAccepted names the shapes whose request equals the request without a
// tool choice and that are not defects.
func r117tcAccepted(dir, shape string) string {
	switch dir {
	case "perplexity":
		return "the Agent API selects tools itself: toolChoice warns (the warning is lost behind the fake server's unparsable reply); none sends no tools"
	case "prodia":
		return "no tool support: tools and toolChoice are warnings (lost behind the fake server's unparsable reply)"
	case "replicate":
		return "no tool support: tools are never sent"
	case "xai":
		if shape == "tool-unknown-name" || shape == "tool-empty-name" {
			return "TS xai-responses-prepare-tools: a tool choice naming an unknown tool sends no tool_choice, no warning"
		}
	}
	return ""
}
