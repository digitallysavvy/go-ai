package typesafeai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS: packages/typesafe-ai/src/typesafe-ai-decision-model.test.ts :: rejects provider limits before HTTP for $type
func TestTSPortRejectsProviderLimitsBeforeHTTP(t *testing.T) {
	criteria := make(map[string]interface{}, 256)
	for i := 0; i < 256; i++ {
		criteria[string(rune('A'+i%26))+string(rune('0'+i/26))+string(rune(i))] = nil
	}
	levels := make([]interface{}, 11)
	for i := range levels {
		levels[i] = "Level"
	}
	for name, q := range map[string]provider.DecisionQuestion{
		"choice without instructions":      {Type: "choice", Criteria: map[string]interface{}{}},
		"choice with 256 options":          {Type: "choice", Instructions: "Pick", Criteria: criteria},
		"score with 11 levels":             {Type: "score", Instructions: "Rate", Criteria: levels},
		"score with no levels":             {Type: "score", Criteria: []interface{}{}},
		"score with a null level":          {Type: "score", Criteria: []interface{}{nil}},
		"score with a trailing null level": {Type: "score", Criteria: []interface{}{"Low", nil}},
	} {
		t.Run(name, func(t *testing.T) {
			cs := newCaptureServer(t)
			_, err := cs.decide(t, provider.DecisionCallOptions{State: "test", Questions: map[string]provider.DecisionQuestion{"question": q}})
			var ia *providererrors.InvalidArgumentError
			if !asInvalidArgument(err, &ia) || cs.count() != 0 {
				t.Fatalf("err=%v calls=%d", err, cs.count())
			}
		})
	}
}
