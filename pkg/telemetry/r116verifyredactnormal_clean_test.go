package telemetry

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Property P4 (own generator): a value with nothing to redact comes back as
// the same Go value (type, bytes, pointer), in every holder and text layer.
func TestR116verifyredactnormalCleanUnchanged(t *testing.T) {
	n := 0
	for tn, tpl := range r116vrnTemplates() {
		// benign twin: same keys, the credential positions renamed
		clean := strings.NewReplacer(`"authorization"`, `"note"`, `"headers"`, `"hdrs"`, `"apiKey"`, `"label"`, `"byok"`, `"byo"`, `"domain_secrets"`, `"domains"`, `"id":"openai.mcp"`, `"id":"x"`, `"mcp"`, `"function"`).Replace(tpl)
		if r116vrnLeaksText(clean) && false {
			continue
		}
		for _, tl := range r116vrnTextLayers() {
			txt := tl.f(clean)
			if tl.name == "str3" || tl.name == "str-sse-str" || tl.name == "sse-str" {
				continue // past the layer limit once a holder adds one: replaced by design
			}
			for _, gw := range r116vrnGoWraps() {
				if strings.HasSuffix(gw.name, "raw") && !json.Valid([]byte(txt)) {
					continue // a RawMessage that is not one JSON value cannot be encoded
				}
				v := gw.f(txt)
				out, ch := redactBody(v)
				n++
				if ch {
					t.Errorf("tpl=%s text=%s go=%s: changed a value with no credential\n in %.160q\n out %.160q", tn, tl.name, gw.name, txt, out)
					continue
				}
				if !reflect.DeepEqual(out, v) {
					t.Errorf("tpl=%s text=%s go=%s: not the original value", tn, tl.name, gw.name)
				}
			}
		}
	}
	t.Logf("%d clean combos", n)
}

func r116vrnLeaksText(s string) bool { return strings.Contains(s, r116vrnM) && false }

func TestR116verifyredactnormalTypesOnlyWhenRedacted(t *testing.T) {
	ordered := jsonorder.New()
	ordered.Set("b", 1)
	ordered.Set("a", 2)
	cleanTool := types.Tool{Name: "f", Type: "function"}
	mcp := r116vrnTool()
	mcp.ProviderOptions = map[string]interface{}{"label": "x"}
	mcp.ProviderArgs = map[string]interface{}{"server_label": "x", "require_approval": "never"}
	vals := []struct {
		name string
		v    interface{}
		sc   scope
	}{
		{"tools typed", []types.Tool{cleanTool, mcp}, scopeTools},
		{"tools defs", []map[string]interface{}{{"id": "openai.mcp", "args": map[string]interface{}{"server_label": "x"}}}, scopeTools},
		{"tools any", []interface{}{map[string]interface{}{"id": "openai.mcp", "args": map[string]interface{}{"server_label": "x"}}}, scopeTools},
		{"ordered", []*jsonorder.Object{ordered}, scopeTools},
		{"ordered any", []interface{}{ordered}, scopeTools},
		{"options", map[string]interface{}{"gateway": map[string]interface{}{"order": []string{"a"}}, "openai": map[string]interface{}{"x": 1}}, scopeOptions},
		{"options typed", map[string]map[string]interface{}{"gateway": {"only": []string{"a"}}}, scopeOptions},
		{"body struct", struct {
			Tools []types.Tool `json:"tools"`
		}{[]types.Tool{cleanTool}}, scopeBody},
		{"body named", r116vrnNamedStr(`{"a":1}`), scopeBody},
	}
	for _, c := range vals {
		out, ch := redactValue(c.v, c.sc)
		if ch || !reflect.DeepEqual(out, c.v) {
			t.Errorf("%s: changed=%v out=%#v", c.name, ch, out)
		}
	}
	// ordered map keeps its order when a sibling is redacted
	def := jsonorder.New()
	def.Set("type", "provider-defined")
	def.Set("name", "n")
	def.Set("id", "openai.mcp")
	def.Set("args", map[string]interface{}{"authorization": r116vrnM})
	out, ch := redactToolsValue(reflect.ValueOf([]*jsonorder.Object{def}))
	if !ch {
		t.Fatal("not redacted")
	}
	got := out.Interface().([]*jsonorder.Object)[0]
	if strings.Join(got.Keys(), ",") != "type,name,id,args" {
		t.Errorf("key order lost: %v", got.Keys())
	}
}
