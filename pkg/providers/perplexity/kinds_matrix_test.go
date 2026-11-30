package perplexity

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func init() {
	// A provider called directly can be handed a state that contains itself:
	// an argument error, not a recursion (only maps and slices are walked).
	adversarial.Register(adversarial.Entry{
		Name:  "providers/perplexity.countDecisionImages",
		Check: kindsmatrix.ErrorOnCycleIn("", adversarial.GroupMap, adversarial.GroupSlice),
		Call:  func(v any) (any, error) { return countDecisionImages(v) },
	})
	adversarial.Register(adversarial.Entry{
		Name:  "providers/perplexity.countDecisionImagesPath",
		Check: kindsmatrix.ErrorOnCycleIn("", adversarial.GroupMap, adversarial.GroupSlice),
		Call:  func(v any) (any, error) { return countDecisionImagesPath(v, cycleguard.New()) },
	})
}

var references = map[string]string{
	"providers/perplexity.countDecisionImages":     "none: decision state is newer than the reference",
	"providers/perplexity.countDecisionImagesPath": "none: decision state is newer than the reference",
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
