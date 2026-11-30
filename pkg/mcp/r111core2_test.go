package mcp

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

type r111core2Panics struct{ v interface{} }

func (p r111core2Panics) MarshalJSON() ([]byte, error) { panic(p.v) }

// A value in a tool schema, metadata or Extra whose MarshalJSON panics makes
// the encoding return an error that names what was written; http.ErrAbortHandler
// goes on.
func TestR111core2MarshalPanickingMarshaler(t *testing.T) {
	var rt interface{}
	func() {
		defer func() { rt = recover() }()
		var s []int
		_ = s[3]
	}()
	for name, pv := range map[string]interface{}{"string": "boom", "error": errors.New("boom"), "runtime": rt} {
		bad := map[string]interface{}{"x": r111core2Panics{pv}}
		for what, v := range map[string]interface{}{
			"tool":    MCPTool{Name: "t", InputSchema: bad},
			"toolExt": MCPTool{Name: "t", Extra: bad},
			"message": MCPMessage{JSONRpc: "2.0", Method: "m", Params: json.RawMessage(`{}`)},
		} {
			_, err := json.Marshal(v)
			if what == "message" {
				if err != nil {
					t.Errorf("%s/%s: %v", name, what, err)
				}
				continue
			}
			if err == nil || !errors.Is(err, cycleguard.ErrMarshalPanic) || !strings.Contains(err.Error(), "MCPTool") {
				t.Errorf("%s/%s: err = %v", name, what, err)
			}
		}
	}
	defer func() {
		if r := recover(); r != http.ErrAbortHandler { //nolint:errorlint // the sentinel itself
			t.Fatalf("recovered %v, want http.ErrAbortHandler", r)
		}
	}()
	_, _ = json.Marshal(MCPTool{Name: "t", InputSchema: map[string]interface{}{"x": r111core2Panics{http.ErrAbortHandler}}})
	t.Fatal("ErrAbortHandler was swallowed")
}
