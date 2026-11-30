package tool

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial/schemakinds"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func init() {
	schemakinds.Register()
	// L58: the guard must check the value the walk then recurses into (a
	// schema wrapper resolves to a map); a cyclic schema is dropped, not walked.
	adversarial.Register(adversarial.Entry{
		Name: "providerutils/tool.SanitizeAnthropicSchema",
		Call: func(v any) (any, error) { return SanitizeAnthropicSchema(v), nil },
	})
}

var references = map[string]string{
	"providerutils/tool.SanitizeAnthropicSchema": kindsmatrix.ReferenceCommit,
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
