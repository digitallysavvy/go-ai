package moonshot

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

func r115budgetrevSchema(v any) map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{"p": map[string]any{"type": "object", "x": v}}}
}

// Round 115 review: legitimate sharing (an enum shared by 5,000 properties,
// a default list shared by 500 definitions, polynomial sharing three levels
// deep) is accepted; the adversarial shapes (padding in front of a ladder,
// prefix windows of one array, a map-key ladder) are rejected.
func TestR115budgetrevMFJSMatrix(t *testing.T) {
	old := mfjsMaxWork
	mfjsMaxWork = cycleguard.WorkLimit / 8
	defer func() { mfjsMaxWork = old }()
	for _, c := range adversarial.RevCases() {
		if strings.HasPrefix(c.Name, "typed") || c.Name == "mixed40" {
			continue // the copy walks maps and slices only
		}
		if c.Accept {
			// at 1/8 of the limit the largest accepted cases are rejected: run them at the real one
			mfjsMaxWork = cycleguard.WorkLimit
		} else {
			mfjsMaxWork = cycleguard.WorkLimit / 8
		}
		_, err := NormalizeJSONSchemaForMFJS(r115budgetrevSchema(c.Build()))
		if c.Accept && err != nil {
			t.Errorf("%s: rejected: %v", c.Name, err)
		}
		if !c.Accept && (err == nil || !strings.Contains(err.Error(), "repeats shared subschemas")) {
			t.Errorf("%s: err = %v", c.Name, err)
		}
	}
}
