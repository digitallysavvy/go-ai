package codemode

import (
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r111core2Panics struct{ v interface{} }

func (p r111core2Panics) MarshalJSON() ([]byte, error) { panic(p.v) }

// A tool schema that holds a value whose MarshalJSON panics is listed without
// a schema: the call returns, whatever the panic value is; only
// http.ErrAbortHandler goes on.
func TestR111core2ToolPromptPanickingMarshaler(t *testing.T) {
	for name, pv := range map[string]interface{}{
		"string": "boom", "error": http.ErrBodyNotAllowed, "runtime": []int(nil),
	} {
		if name == "runtime" {
			pv = func() (e interface{}) {
				defer func() { e = recover() }()
				var s []int
				_ = s[3]
				return nil
			}()
		}
		tools := ToolSet{"t": {Name: "t", Description: "d", Parameters: map[string]interface{}{
			"type": "object", "properties": map[string]interface{}{"x": map[string]interface{}{"default": r111core2Panics{pv}}},
		}}}
		got := BuildCodeModeToolDescription(tools, ToolDiscoveryDescription)
		if !strings.Contains(got, "t") {
			t.Errorf("%s: description lost the tool: %.80s", name, got)
		}
	}
	defer func() {
		if r := recover(); r != http.ErrAbortHandler { //nolint:errorlint // the sentinel itself
			t.Fatalf("recovered %v, want http.ErrAbortHandler", r)
		}
	}()
	BuildCodeModeToolDescription(ToolSet{"t": types.Tool{Name: "t", Parameters: map[string]interface{}{"x": r111core2Panics{http.ErrAbortHandler}}}}, ToolDiscoveryDescription)
	t.Fatal("ErrAbortHandler was swallowed")
}
