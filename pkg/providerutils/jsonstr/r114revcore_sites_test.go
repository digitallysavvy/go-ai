package jsonstr

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"testing"
)

// Files whose request builders marshal caller-supplied values (provider
// options, schemas, message parts): every encoding/json Marshal call in them
// goes through StdMarshalRecovering, so a MarshalJSON that panics is an error
// and not a crash. Paths are relative to pkg/.
var r114revcoreRecoveringFiles = []string{
	"providers/anthropic/call_options.go", "providers/anthropic/has_circular_schema_reference.go",
	"providers/anthropic/context_management_json.go", "providers/bytedance/video_model.go",
	"providers/bytedance/image_model_options.go", "providers/elevenlabs/transcription_model_options.go",
	"providers/gemini/schema.go", "providers/gemini/ordered_json.go", "providers/google/json_stringify.go",
	"providers/google/video_model.go", "providers/googlevertex/video_model.go", "providers/klingai/types.go",
	"providers/klingai/video_model.go", "providers/luma/image_model_options.go",
	"providers/moonshot/provider_options.go", "providers/openresponses/language_model.go",
	"providers/tencent/video_options.go", "providers/bedrock/image_model.go",
	"providers/bedrock/reranking_model.go", "providers/bedrock/embedding_model.go",
	"providers/perplexity/decision_state.go", "providers/typesafeai/decision_model.go",
	"providers/openai/transcription_model.go", "providers/azure/azure_mai_image_model.go",
	"providers/lmnt/speech_model.go", "providerutils/chunk_schema.go",
	// round 114 integrator 0ff68b5a3 and round 115 revrest
	"harness/spec.go", "harness/agent.go", "harness/settings.go", "harness/grokbuild/question_tool.go",
	"workflow/serializable_schema.go", "tui/renderer.go", "provider/decision_model.go",
	"provider/extraction_model.go", "providers/openai/tool/provider_tool.go", "providers/gateway/provider.go",
}

// r115integNoCallerValue lists, per file, the functions whose direct
// json.Marshal reads no caller value (SDK strings / structs of SDK types, a
// decoded tree) or that recover themselves; read by the round-114 integrator
// (0ff68b5a3) and the round-115 integrator.
var r115integNoCallerValue = map[string]map[string]string{
	"harness/grokbuild/question_tool.go": {"fingerprintJSON": "decoded question records", "parseGrokBuildQuestionRequest": "behind its own recover (round 114)"},
	"harness/spec.go":                    {"MarshalJSON": "Prompt text, filtering lists and warning records are SDK strings"},
	"provider/extraction_model.go":       {"MarshalJSON": "SDK source records (strings); the answer value goes through StdMarshalRecovering"},
	"tui/renderer.go":                    {"orderedInputTree": "a tree decoded from JSON text"},
	"workflow/serializable_schema.go":    {"MarshalJSON": "serializable tool definitions (SDK records)", "marshalCatching": "recovers itself", "jsonString": "reached only through ajvJSONString, which recovers", "marshalChecked": "reached only through ajvMarshal and jsonString, which recover"},
}

func TestR114revcoreCallerValueSitesRecover(t *testing.T) {
	for _, rel := range r114revcoreRecoveringFiles {
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "..", filepath.FromSlash(rel)), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if ok && r115integNoCallerValue[rel][fd.Name.Name] != "" {
				fd.Body = nil // listed: its direct calls read no caller value
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if s, ok := c.Fun.(*ast.SelectorExpr); ok {
				if id, ok := s.X.(*ast.Ident); ok && id.Name == "json" && (s.Sel.Name == "Marshal" || s.Sel.Name == "MarshalIndent") {
					t.Errorf("%s: direct json.%s call; use jsonstr.StdMarshalRecovering for caller values", rel, s.Sel.Name)
				}
			}
			return true
		})
	}
}
