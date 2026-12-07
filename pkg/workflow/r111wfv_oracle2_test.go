package workflow

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// r111wfvReference is the second oracle of the JSON-view claim, written
// independently of ajvInputView: what ValidateSerializableToolInput gives must
// equal validating json.Unmarshal(json.Marshal(defaulted input)) decoded by
// the generic decoder (maps, []interface{}, float64). It shares only the
// steps that come before the view (the cycle check, the schema normalization
// and schema.ApplyDefaults) and the walker run on a generic value.
//
// A value encoding/json cannot encode (an error or a panic) is an issue that
// names it ("must be JSON-encodable"), never a pass (round-110 ruling 2).
func r111wfvReference(sch map[string]interface{}, input interface{}) (res r110wfvResult, unencodable bool) {
	if err := cycleguard.Check(input); err != nil {
		if errors.Is(err, cycleguard.ErrTooDeep) {
			return r110wfvResult{class: "invalid", text: r110wfvPrefix + "data must not be nested more than 10000 levels deep"}, false
		}
		return r110wfvResult{class: "invalid", text: r110wfvPrefix + "data must not contain a reference cycle"}, false
	}
	if sch == nil {
		// No schema: any value that encodes is valid; one that does not is
		// the "must be JSON-encodable" issue (cr-r111-wfv CR-1).
		if _, ok := r111wfvMarshal(input); !ok {
			return r110wfvResult{class: "invalid"}, true
		}
		return r110wfvResult{class: "valid"}, false
	}
	norm, err := marshalSchema(sch, false)
	if err != nil {
		return r110wfvResult{class: "error"}, false
	}
	b, ok := r111wfvEncodeDefaulted(norm, input)
	if !ok {
		return r110wfvResult{class: "invalid"}, true
	}
	var g interface{}
	if err := json.Unmarshal(b, &g); err != nil {
		// Only the decoder's depth limit (10000) fails on encoder output.
		return r110wfvResult{class: "invalid", text: r110wfvPrefix + "data must not be nested more than 10000 levels deep"}, false
	}
	return r110wfvCurrent(sch, g), false
}

// r111wfvMarshal is json.Marshal under a recover; ok is false for an error
// or a panic.
func r111wfvMarshal(v interface{}) (b []byte, ok bool) {
	defer func() {
		if recover() != nil {
			b, ok = nil, false
		}
	}()
	b, err := json.Marshal(v)
	return b, err == nil
}

// TestR111wfvSecondOracleMatrix runs the reference over every acyclic,
// non-explosive cell of the r110wfv matrix (all kinds x all shapes) and
// requires the same class and the same issue text (an unencodable input: an
// issue saying so). A difference is a defect of the input view.
func TestR111wfvSecondOracleMatrix(t *testing.T) {
	cases := r110wfvCases()
	var diffs []string
	n, deferred := 0, 0
	start := time.Now()
	for _, c := range cases {
		if c.kind.cyclic || c.shape.cyclic || c.shape.explosive || strings.Contains(c.kind.name, "hides-cycle") {
			continue
		}
		if r110wfvRace && (c.kind.heavy || r110wfvRaceDeferredKinds[c.kind.name]) {
			deferred++
			continue
		}
		n++
		sch := c.shape.schema
		cur, _ := r110wfvGuard(func() r110wfvResult { return r110wfvCurrent(sch(), c.shape.place(c.kind.build())) })
		var unenc bool
		ref, _ := r110wfvGuard(func() r110wfvResult {
			r, u := r111wfvReference(sch(), c.shape.place(c.kind.build()))
			unenc = u
			return r
		})
		switch {
		case cur.class == "panic" || cur.class == "hang" || ref.class == "panic" || ref.class == "hang":
			diffs = append(diffs, fmt.Sprintf("%s: current %s %q, reference %s %q", c.name(), cur.class, cur.text, ref.class, ref.text))
		case unenc:
			if cur.class != "invalid" || !strings.Contains(cur.text, "must be JSON-encodable") {
				diffs = append(diffs, fmt.Sprintf("%s: unencodable input: current %s %q, want a \"must be JSON-encodable\" issue", c.name(), cur.class, cur.text))
			}
		case cur.class != ref.class || cur.text != ref.text:
			diffs = append(diffs, fmt.Sprintf("%s: current %s %q, reference %s %q", c.name(), cur.class, cur.text, ref.class, ref.text))
		}
	}
	sort.Strings(diffs)
	for i, d := range diffs {
		if i == 60 && os.Getenv("R111WFV_ALL") == "" {
			t.Errorf("... and %d more", len(diffs)-60)
			break
		}
		t.Error(d)
	}
	t.Logf("r111wfv second oracle: %d cells (%d deferred under -race) in %v, %d differences", n, deferred, time.Since(start), len(diffs))
}

// r111wfvEncodeDefaulted is json.Marshal of the input with the (normalized)
// schema's defaults applied, as ValidateSerializableToolInput fills them.
func r111wfvEncodeDefaulted(norm map[string]interface{}, input interface{}) ([]byte, bool) {
	return r111wfvMarshal(schema.ApplyDefaults(input, schema.NewSimpleJSONSchema(stripSchemaFormats(norm).(map[string]interface{}))))
}

// r111wfvUnencodable reports whether the reference finds the defaulted input
// unencodable (the check alone, without the reference's validation run).
func r111wfvUnencodable(sch map[string]interface{}, input interface{}) bool {
	if cycleguard.Check(input) != nil {
		return false
	}
	if sch == nil {
		_, ok := r111wfvMarshal(input)
		return !ok
	}
	norm, err := marshalSchema(sch, false)
	if err != nil {
		return false
	}
	_, ok := r111wfvEncodeDefaulted(norm, input)
	return !ok
}
