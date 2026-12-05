package alibaba

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r110provfixForeign struct{ A string }

func TestR110provfixEmbeddingOptionsTypedNilIsAbsent(t *testing.T) {
	for name, v := range map[string]interface{}{
		"foreignNilPtr": (*r110provfixForeign)(nil),
		"ownNilPtr":     (*AlibabaEmbeddingModelOptions)(nil),
		"nilMap":        map[string]interface{}(nil),
	} {
		got, err := extractAlibabaEmbeddingOptions(&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"alibaba": v}})
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if got != (AlibabaEmbeddingModelOptions{}) {
			t.Errorf("%s: got %+v, want the zero options", name, got)
		}
	}
}
