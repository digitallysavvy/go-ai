package responses

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	openaitool "github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
)

// Class B: provider tool args (restored TS-shaped ProviderArgs) match config
// keys exactly: "VectorStoreIds" / "MAXNUMRESULTS" are unknown args.
func TestR102clscToolArgsAreCaseExact(t *testing.T) {
	read := func(args map[string]interface{}) openaitool.FileSearchConfig {
		var cfg openaitool.FileSearchConfig
		toolConfig(types.Tool{Type: types.ToolTypeProviderDefined, ProviderArgs: args}, &cfg)
		return cfg
	}
	exact := read(map[string]interface{}{"vectorStoreIds": []interface{}{"vs"}, "maxNumResults": 3})
	if len(exact.VectorStoreIDs) != 1 || exact.MaxNumResults == nil || *exact.MaxNumResults != 3 {
		t.Fatalf("exact keys: %+v", exact)
	}
	folded := read(map[string]interface{}{"VectorStoreIds": []interface{}{"vs"}, "MAXNUMRESULTS": 3})
	if folded.VectorStoreIDs != nil || folded.MaxNumResults != nil {
		t.Errorf("case-folded keys applied: %+v", folded)
	}
}
