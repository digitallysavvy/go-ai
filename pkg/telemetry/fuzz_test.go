package telemetry

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

// FuzzRedactByokValue fuzzes telemetry.redactByokValue (registry row pkg/telemetry.redactByokValue).
func FuzzRedactByokValue(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "telemetry.redactByokValue",
		Call: func(v any) (any, error) {
			return redactByokValue(v), nil
		},
	}, fuzzkit.Options{})
}
