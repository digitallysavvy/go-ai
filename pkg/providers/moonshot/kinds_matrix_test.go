package moonshot

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func init() {
	adversarial.Register(adversarial.Entry{
		Name:  "providers/moonshot.NormalizeJSONSchemaForMFJS",
		Check: kindsmatrix.ErrorOnCycle("", adversarial.GroupMarshaler),
		Call: func(v any) (any, error) {
			return NormalizeJSONSchemaForMFJS(map[string]any{"type": "object", "properties": map[string]any{"x": v}})
		},
	})
}

var references = map[string]string{
	"providers/moonshot.NormalizeJSONSchemaForMFJS": kindsmatrix.ReferenceCommit,
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
