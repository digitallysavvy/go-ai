package perplexity

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

func TestR113dagCountDecisionImagesVisitsASharedDAGOncePerNode(t *testing.T) {
	img := map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,AAAA"}}
	for _, name := range []string{"map", "slice"} {
		name := name
		t.Run(name, func(t *testing.T) {
			adversarial.AssertLinearSteps(t, "countDecisionImagesPath", name, 12, 120, func(levels int) int {
				path := cycleguard.New()
				var v any = img
				for i := 0; i < levels; i++ {
					if name == "map" {
						v = map[string]any{"a": v, "b": v}
					} else {
						v = []any{v, v}
					}
				}
				n, err := countDecisionImagesPath(v, path)
				if err != nil || n != 1<<levels {
					t.Fatalf("count %d err %v, want %d", n, err, 1<<levels)
				}
				return path.Done().Calls()
			})
		})
	}
}
