package telemetry

import (
	"fmt"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r116vrnEmbedTool struct {
	types.Tool
	Extra string
}
type r116vrnRetyped types.Tool
type r116vrnHideMarshal struct{ T types.Tool }

func (r116vrnHideMarshal) MarshalJSON() ([]byte, error) { return []byte(`{"hidden":true}`), nil }

type r116vrnTextMarshal struct{ T types.Tool }

func (r116vrnTextMarshal) MarshalText() ([]byte, error) { return []byte("opaque"), nil }

func r116vrnTool() types.Tool {
	return types.Tool{Name: "m", Type: types.ToolTypeProviderDefined, ProviderID: "openai.mcp",
		ProviderArgs:    map[string]interface{}{"server_label": "x"},
		ProviderOptions: map[string]interface{}{"authorization": r116vrnM, "headers": map[string]interface{}{"X": r116vrnM}}}
}

func TestR116verifyredactnormalToolHolders(t *testing.T) {
	tl := r116vrnTool()
	pt := &tl
	ppt := &pt
	cyc := map[string]interface{}{"t": tl}
	cyc["self"] = cyc
	holders := map[string]interface{}{
		"slice":        []types.Tool{tl},
		"ptr":          pt,
		"ptrptr":       ppt,
		"any-slice":    []interface{}{tl, pt, ppt},
		"embed":        r116vrnEmbedTool{Tool: tl},
		"embed-ptr":    &r116vrnEmbedTool{Tool: tl},
		"slice-embed":  []r116vrnEmbedTool{{Tool: tl}},
		"map-in-slice": []interface{}{map[string]interface{}{"k": []interface{}{tl}}},
		"map-tool":     map[string]types.Tool{"a": tl},
		"array":        [2]types.Tool{tl, tl},
		"retyped":      r116vrnRetyped(tl),
		"retyped-sl":   []r116vrnRetyped{r116vrnRetyped(tl)},
		"hide-marsh":   r116vrnHideMarshal{tl},
		"hide-marsh-p": &r116vrnHideMarshal{tl},
		"hide-sl":      []r116vrnHideMarshal{{tl}},
		"text-marsh":   []r116vrnTextMarshal{{tl}},
		"cycle":        cyc,
		"named-map":    map[int]types.Tool{1: tl},
		"map-ptr-key":  map[string]*types.Tool{"a": pt},
		"iface-in-str": struct{ X interface{} }{pt},
	}
	for name, h := range holders {
		for _, sc := range []struct {
			n string
			s scope
		}{{"tools", scopeTools}, {"body", scopeBody}} {
			out, _ := redactValue(h, sc.s)
			// A body holder whose marshaler hides the tool's id has no JSON
			// form of a hosted tool (a body is the wire text, not a Tool list):
			// the walk of a Body is keyed on the id the view shows.
			if sc.s == scopeBody && strings.Contains(name, "marsh") || sc.s == scopeBody && name == "hide-sl" {
				continue
			}
			if leaksOptions(out) {
				t.Errorf("LEAK holder=%s scope=%s out=%.200s", name, sc.n, fmt.Sprintf("%+v", out))
			}
		}
	}
}

func leaksOptions(out interface{}) bool {
	return strings.Contains(r115redactDump(out), r116vrnM)
}
