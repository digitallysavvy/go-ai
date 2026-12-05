package workflow

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

// Round 120 closeout: the serializable-schema marshal guards run under
// guard.Call / CallIsolated. The input is the caller's value: a MarshalJSON that
// faults with any value is an issue about the input (never a crash, never a hang),
// a value whose own Error method panics or ends the goroutine is named by type, and
// a Goexit in the marshaler ends the goroutine that called (here a guard.Go
// goroutine: reported there, nothing waits for ever).
type r120coGoexit struct{}

func (r120coGoexit) MarshalJSON() ([]byte, error) { runtime.Goexit(); return nil, nil }

func r120coRooted(t *testing.T, fn func()) *guard.Fault {
	t.Helper()
	got := make(chan *guard.Fault, 1)
	guard.Go("r120 closeout cell", fn, func(f *guard.Fault) { got <- f })
	select {
	case f := <-got:
		return f
	case <-time.After(60 * time.Second): // failure net only
		t.Fatal("HANG")
		return nil
	}
}

func TestR120closeoutMarshalFaultsBecomeIssues(t *testing.T) {
	values := []interface{}{"boom", 42, nil}
	for _, pv := range panicvals.All() {
		values = append(values, pv.V)
	}
	inputs := map[string]func(v interface{}) interface{}{
		"view": func(v interface{}) interface{} {
			return map[string]interface{}{"a": []interface{}{r111wfvPanicWith{v}}}
		},
		"typed": func(v interface{}) interface{} { return r111wfvPanicWith{v} },
	}
	schemas := map[string]map[string]interface{}{
		"none":  {},
		"enum":  {"enum": []interface{}{1}},
		"const": {"const": r111wfvPanicWith{"c"}},
		"uniq":  {"type": "array", "uniqueItems": true},
	}
	for iname, mk := range inputs {
		for sname, sch := range schemas {
			for i, v := range values {
				name := iname + "/" + sname + "/" + string(rune('a'+i))
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					var issues string
					f := r120coRooted(t, func() {
						_, err := ValidateSerializableToolInput(SerializableToolDef{Name: "t", Parameters: sch}, mk(v))
						if err != nil {
							issues = err.Error()
						}
					})
					if f != nil {
						t.Fatalf("the marshaler fault escaped as a fault of the goroutine: %v", f)
					}
					if issues == "" && sname == "none" {
						t.Fatal("a marshaler that panics was accepted")
					}
				})
			}
		}
	}
}

func TestR120closeoutMarshalerGoexitEndsOnlyItsGoroutine(t *testing.T) {
	for name, sch := range map[string]map[string]interface{}{"none": {}, "enum": {"enum": []interface{}{1}}} {
		t.Run(name, func(t *testing.T) {
			f := r120coRooted(t, func() {
				_, _ = ValidateSerializableToolInput(SerializableToolDef{Name: "t", Parameters: sch}, map[string]interface{}{"a": r120coGoexit{}})
				t.Error("the validation went on after a Goexit of the marshaler")
			})
			if f == nil || f.Kind != guard.Goexit {
				t.Fatalf("fault = %v, want the Goexit reported by the rooting guard.Go", f)
			}
		})
	}
	t.Run("schema", func(t *testing.T) {
		f := r120coRooted(t, func() { _, _ = marshalSchema(r120coGoexit{}, false) })
		if f == nil || f.Kind != guard.Goexit {
			t.Fatalf("fault = %v, want a Goexit", f)
		}
	})
}

// The text of a panic value whose Error method ends the goroutine is the type
// name (isolated: the goroutine of the validation survives).
func TestR120closeoutPanicValueErrorGoexitIsNamedByType(t *testing.T) {
	var s string
	if f := r120coRooted(t, func() { s = ajvPanicText(panicvals.All()[3].V) }); f != nil {
		t.Fatalf("fault: %v", f)
	}
	if !strings.HasPrefix(s, "a ") {
		t.Fatalf("text = %q", s)
	}
}

func TestR120closeoutMarshalSchemaFaultIsAnError(t *testing.T) {
	for i, pv := range panicvals.All() {
		var err error
		if f := r120coRooted(t, func() { _, err = marshalSchema(r111wfvPanicWith{pv.V}, false) }); f != nil {
			t.Fatalf("%d %s: fault %v", i, pv.Name, f)
		}
		if err == nil || !strings.Contains(err.Error(), "not serializable") {
			t.Fatalf("%s: err = %v", pv.Name, err)
		}
	}
}
