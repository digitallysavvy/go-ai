package jsonstr

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func init() {
	// Marshal retries a failed encode with the non-finite floats replaced: a
	// cyclic value is an error from the first encode, never a walk.
	adversarial.Register(adversarial.Entry{
		Name:  "providerutils/jsonstr.replaceNonFinite",
		Check: kindsmatrix.ErrorOnCycle("", adversarial.GroupMarshaler),
		Call: func(v any) (any, error) {
			b, err := Marshal(map[string]any{"v": v})
			return string(b), err
		},
	})
	// StdMarshalOmittingUnsupported (round 112) walks the value itself to
	// skip func / chan members: a cycle is an error from its cycleguard.Check
	// before the walk, never a stack overflow.
	adversarial.Register(adversarial.Entry{
		Name:  "providerutils/jsonstr.StdMarshalOmittingUnsupported",
		Check: kindsmatrix.ErrorOnCycle("", adversarial.GroupMarshaler),
		Call: func(v any) (any, error) {
			b, err := StdMarshalOmittingUnsupported(map[string]any{"v": v})
			return string(b), err
		},
	})
}

func init() {
	// The checked door (round 121): a value or target that reaches itself is
	// an error from the door on every release, never a fatal error.
	for name, call := range map[string]func(any) (any, error){
		"providerutils/jsonstr.StdMarshal": func(v any) (any, error) {
			b, err := StdMarshal(map[string]any{"v": v})
			return string(b), err
		},
		"providerutils/jsonstr.StdMarshalIndent": func(v any) (any, error) {
			b, err := StdMarshalIndent(map[string]any{"v": v}, "", " ")
			return string(b), err
		},
		"providerutils/jsonstr.StdEncode": func(v any) (any, error) {
			var buf bytes.Buffer
			err := StdEncode(json.NewEncoder(&buf), map[string]any{"v": v})
			return buf.String(), err
		},
	} {
		e := adversarial.Entry{
			Name:  name,
			Check: kindsmatrix.ErrorOnCycle("", adversarial.GroupMarshaler),
			Call:  call,
		}
		if name == "providerutils/jsonstr.StdMarshalIndent" {
			// json.MarshalIndent is Marshal plus a second pass over the text; on a
			// loaded macOS runner the 10,000-pointer chain passed the 10 s CPU bound
			// (StdMarshal passes the same kind in under 3 s).
			e.Skip = map[string]string{"deep-chain-ptr-10k": "known defect: encoding/json MarshalIndent cost on a 10,000-pointer chain, round 121 CI run 47742298137 (macOS)"}
		}
		adversarial.Register(e)
	}
	for name, call := range map[string]func(any) (any, error){
		"providerutils/jsonstr.StdUnmarshal": func(v any) (any, error) { return nil, StdUnmarshal([]byte(`{"a":[1,2]}`), v) },
		"providerutils/jsonstr.StdDecode": func(v any) (any, error) {
			return nil, StdDecode(json.NewDecoder(strings.NewReader(`{"a":[1,2]}`)), v)
		},
	} {
		adversarial.Register(adversarial.Entry{Name: name, Call: call})
	}
}

var references = map[string]string{
	"providerutils/jsonstr.StdMarshal":                    "none: new in round 121 (the checked door)",
	"providerutils/jsonstr.StdMarshalIndent":              "none: new in round 121 (the checked door)",
	"providerutils/jsonstr.StdEncode":                     "none: new in round 121 (the checked door)",
	"providerutils/jsonstr.StdUnmarshal":                  "none: new in round 121 (the checked door)",
	"providerutils/jsonstr.StdDecode":                     "none: new in round 121 (the checked door)",
	"providerutils/jsonstr.replaceNonFinite":              kindsmatrix.ReferenceCommit,
	"providerutils/jsonstr.StdMarshalOmittingUnsupported": "none: new in round 112 (108492886); v0.5.2 has no omitting encoder",
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
