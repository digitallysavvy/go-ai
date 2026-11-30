package gemini

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r111tailSchema(levels int) interface{} {
	var v interface{} = map[string]interface{}{"const": "leaf"}
	for i := 1; i < levels; i++ {
		v = map[string]interface{}{"type": "array", "items": v}
	}
	return v
}

// TestR111tailResponseSchemaDepthLimit: a response schema nested 9,999 levels
// is sanitized (const becomes enum); one nested 10,001 levels is an error
// saying so, never sent with its const left in.
func TestR111tailResponseSchemaDepthLimit(t *testing.T) {
	m := &LanguageModel{}
	build := func(levels int) (map[string]interface{}, error) {
		opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: r111tailSchema(levels)}}
		body, _, _, err := m.buildRequest(context.Background(), opts, false)
		return body, err
	}
	body, err := build(9999)
	if err != nil {
		t.Fatalf("9,999 levels: %v", err)
	}
	gc, _ := body["generationConfig"].(map[string]interface{})
	if gc["responseJsonSchema"] == nil {
		t.Fatalf("no responseJsonSchema in %v", gc)
	}
	if _, err := build(10001); err == nil || !strings.Contains(err.Error(), "nested more than 10000 levels deep") || strings.Contains(err.Error(), "cycle") {
		t.Fatalf("10,001 levels: err = %v", err)
	}
}
