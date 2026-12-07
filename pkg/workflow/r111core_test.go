package workflow

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r111corePar struct {
	Name   string         `json:"name"`
	Parent *r111corePar   `json:"-"`
	Kids   []*r111corePar `json:"kids,omitempty"`
}

type r111coreSelf struct {
	Self *r111coreSelf
	X    int
}

func (m *r111coreSelf) MarshalJSON() ([]byte, error) { return json.Marshal(map[string]int{"x": m.X}) }

type r111coreBomb struct{ v any }

func (b r111coreBomb) MarshalJSON() ([]byte, error) { panic(b.v) }

// The cycle search of MarshalSchema reads what encoding/json reads: a back
// pointer json does not write, and a field behind a MarshalJSON, are no cycle.
func TestR111coreMarshalSchemaOnlyJSONCyclesFail(t *testing.T) {
	root := &r111corePar{Name: "root"}
	root.Kids = []*r111corePar{{Name: "c", Parent: root}}
	if _, err := MarshalSchema(map[string]interface{}{"type": "object", "x": root}); err != nil {
		t.Fatalf("json:\"-\" parent pointer: %v", err)
	}
	m := &r111coreSelf{X: 1}
	m.Self = m
	if _, err := MarshalSchema(map[string]interface{}{"type": "object", "x": m}); err != nil {
		t.Fatalf("marshaler with a self pointer: %v", err)
	}
	cyc := map[string]interface{}{"type": "object"}
	cyc["self"] = cyc
	_, err := MarshalSchema(cyc)
	if err == nil || !strings.Contains(err.Error(), "encountered a cycle via map[string]interface {}") {
		t.Fatalf("real cycle: %v", err)
	}
}

func TestR111coreMarshalSchemaPanickingMarshalerIsAnError(t *testing.T) {
	s := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": r111coreBomb{"boom"}}}
	_, err := MarshalSchema(s)
	if err == nil || !strings.Contains(err.Error(), "panicked at schema.properties.a") {
		t.Fatalf("MarshalSchema: %v", err)
	}
	_, err = SerializeToolSet([]types.Tool{{Name: "t", Parameters: s}})
	if err == nil || !strings.Contains(err.Error(), "panicked") {
		t.Fatalf("SerializeToolSet: %v", err)
	}
}

// http.ErrAbortHandler ends a request on purpose: recovering it would turn an
// abort into a value error.
func TestR111coreMarshalCatchingLetsAbortHandlerThrough(t *testing.T) {
	defer func() {
		if r := recover(); r != http.ErrAbortHandler { //nolint:errorlint // the sentinel itself
			t.Fatalf("recovered %v, want http.ErrAbortHandler", r)
		}
	}()
	_, _, _ = marshalCatching(r111coreBomb{http.ErrAbortHandler})
	t.Fatal("no panic")
}
