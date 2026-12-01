package jsonstr

import (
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

var references = map[string]string{
	"providerutils/jsonstr.replaceNonFinite":              kindsmatrix.ReferenceCommit,
	"providerutils/jsonstr.StdMarshalOmittingUnsupported": "none: new in round 112 (108492886); v0.5.2 has no omitting encoder",
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
