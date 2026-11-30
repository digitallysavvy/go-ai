package openai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func init() {
	adversarial.Register(adversarial.Entry{
		Name:  "providers/openai.NormalizeOpenAIJSONSchema",
		Check: kindsmatrix.ErrorOnCycle("", adversarial.GroupMarshaler),
		Call: func(v any) (any, error) {
			out, _, err := NormalizeOpenAIJSONSchema(map[string]any{"type": "object", "properties": map[string]any{"x": v}})
			return out, err
		},
	})
	// The JSON text of a decision state part: a value that cannot be encoded
	// is an error before the text reaches the walker.
	adversarial.Register(adversarial.Entry{
		Name: "providers/openai.decisionIsInputJSONData.visit",
		Call: func(v any) (any, error) {
			b, err := kindsmatrix.Encode(map[string]any{"v": v})
			if err != nil {
				return nil, err
			}
			return decisionIsInputJSONData(string(b)), nil
		},
	})
}

var references = map[string]string{
	"providers/openai.NormalizeOpenAIJSONSchema":     kindsmatrix.ReferenceCommit,
	"providers/openai.decisionIsInputJSONData.visit": "none: decision input is newer than the reference",
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
