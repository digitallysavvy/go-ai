package zodlite

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func init() {
	// orderSource.build walks the caller's value in step with the parse of the
	// data: value must be decoded from data, but Validate is exported, so a
	// value with a cycle is handed in with data deep enough to follow it.
	adversarial.Register(adversarial.Entry{
		Name: "internal/zodlite.orderSource.build.walk",
		Call: func(v any) (any, error) {
			data := []byte(strings.Repeat(`{"self":`, 300) + `1` + strings.Repeat(`}`, 300))
			node := Node(func(any, bool, []any) *Issue { return nil })
			return Validate(node, data, v) == nil, nil
		},
	})
}

var references = map[string]string{
	"internal/zodlite.orderSource.build.walk": kindsmatrix.ReferenceCommit,
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
