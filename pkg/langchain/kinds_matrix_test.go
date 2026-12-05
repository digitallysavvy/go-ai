package langchain

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func init() {
	// A value that cannot be encoded is "null": the entry never errors.
	adversarial.Register(adversarial.Entry{
		Name: "langchain.stableJSONString",
		Call: func(v any) (any, error) { return stableJSONString(v), nil },
		Check: func(k adversarial.Kind, o adversarial.Outcome) error {
			if k.Cyclic && k.Group != adversarial.GroupMarshaler && o.Out != `"null"` {
				return errString("cyclic kind " + k.Name + " gave " + o.Out + ", want \"null\"")
			}
			return nil
		},
	})
}

type errString string

func (e errString) Error() string { return string(e) }

var references = map[string]string{
	"langchain.stableJSONString": kindsmatrix.ReferenceCommit,
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
