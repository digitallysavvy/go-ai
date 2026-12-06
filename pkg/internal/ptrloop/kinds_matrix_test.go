package ptrloop_test

import (
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
	"github.com/digitallysavvy/go-ai/pkg/internal/ptrloop"
)

func init() {
	// Find over every hostile kind returns: an error for a value that
	// reaches itself through pointers alone, nil for a loop through a map,
	// slice or struct (the encoder's own error ends those), never a crash or
	// a hang.
	adversarial.Register(adversarial.Entry{
		Name: "internal/ptrloop.Find",
		Call: func(v any) (any, error) { return nil, ptrloop.Find(v) },
		Check: func(k adversarial.Kind, o adversarial.Outcome) error {
			pure := k.Name == "self-pointer" || k.Name == "named-self-pointer"
			if pure && o.Err == "" {
				return fmt.Errorf("kind %q is a pointer loop: Find returned nil", k.Name)
			}
			if !pure && o.Err != "" {
				return fmt.Errorf("kind %q is no pointer loop: Find = %s", k.Name, o.Err)
			}
			return nil
		},
	})
}

var references = map[string]string{
	"internal/ptrloop.Find": "none: new in round 120 (Go 1.27 compatibility); v0.5.2 has no such walk",
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
