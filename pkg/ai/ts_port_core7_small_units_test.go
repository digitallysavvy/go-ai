package ai

import (
	"context"
	"errors"
	"reflect"
	"regexp"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

func tsp7I64(n int64) *int64 { return &n }

func TestTSPortCore7_CalculateTokensPerSecond(t *testing.T) {
	// TS: packages/ai/src/generate-text/calculate-tokens-per-second.test.ts :: calculateTokensPerSecond > should calculate average output tokens per second
	t.Run("average", func(t *testing.T) {
		if got := calculateTokensPerSecond(tsp7I64(10), 500); got != 20 {
			t.Fatalf("got %v, want 20", got)
		}
	})
	// TS: packages/ai/src/generate-text/calculate-tokens-per-second.test.ts :: calculateTokensPerSecond > should return 0 when output token count is unknown
	t.Run("unknown tokens", func(t *testing.T) {
		if got := calculateTokensPerSecond(nil, 500); got != 0 {
			t.Fatalf("got %v, want 0", got)
		}
	})
	// TS: packages/ai/src/generate-text/calculate-tokens-per-second.test.ts :: calculateTokensPerSecond > should return 0 when response time is 0
	t.Run("zero duration", func(t *testing.T) {
		if got := calculateTokensPerSecond(tsp7I64(10), 0); got != 0 {
			t.Fatalf("got %v, want 0", got)
		}
	})
	// TS: packages/ai/src/generate-text/calculate-tokens-per-second.test.ts :: calculateTokensPerSecond > should return 0 when response time is 0 and output tokens are unknown
	t.Run("zero duration unknown tokens", func(t *testing.T) {
		if got := calculateTokensPerSecond(nil, 0); got != 0 {
			t.Fatalf("got %v, want 0", got)
		}
	})
}

func TestTSPortCore7_SumTokenCounts(t *testing.T) {
	// TS: packages/ai/src/generate-text/sum-token-counts.test.ts :: sumTokenCounts > should sum known token counts
	t.Run("sum", func(t *testing.T) {
		if got := sumTokenCounts(tsp7I64(3), tsp7I64(10)); got == nil || *got != 13 {
			t.Fatalf("got %v, want 13", got)
		}
	})
	// TS: packages/ai/src/generate-text/sum-token-counts.test.ts :: sumTokenCounts > should treat one unknown token count as 0
	t.Run("one unknown", func(t *testing.T) {
		if got := sumTokenCounts(nil, tsp7I64(10)); got == nil || *got != 10 {
			t.Fatalf("(nil, 10) = %v", got)
		}
		if got := sumTokenCounts(tsp7I64(3), nil); got == nil || *got != 3 {
			t.Fatalf("(3, nil) = %v", got)
		}
	})
	// TS: packages/ai/src/generate-text/sum-token-counts.test.ts :: sumTokenCounts > should return undefined when both token counts are unknown
	t.Run("both unknown", func(t *testing.T) {
		if got := sumTokenCounts(nil, nil); got != nil {
			t.Fatalf("got %v, want nil", *got)
		}
	})
}

func tsp7FingerprintTool(desc func(context.Context, types.ToolDescriptionOptions) string) []types.Tool {
	return []types.Tool{{Name: "search", DescriptionFunc: desc, Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}}}
}

func TestTSPortCore7_FingerprintTools(t *testing.T) {
	// TS: packages/ai/src/generate-text/tool-fingerprint.test.ts :: fingerprintTools > handles a function-valued description without throwing
	t.Run("function description", func(t *testing.T) {
		fp, err := FingerprintTools(tsp7FingerprintTool(func(context.Context, types.ToolDescriptionOptions) string { return "dynamic description" }))
		if err != nil {
			t.Fatal(err)
		}
		if !regexp.MustCompile(`^[A-Za-z0-9_-]+$`).MatchString(fp["search"]) {
			t.Fatalf("fingerprint = %q", fp["search"])
		}
	})
	// TS: packages/ai/src/generate-text/tool-fingerprint.test.ts :: fingerprintTools > does not depend on the identity of a function description
	t.Run("function identity", func(t *testing.T) {
		a, err := FingerprintTools(tsp7FingerprintTool(func(context.Context, types.ToolDescriptionOptions) string { return "one" }))
		if err != nil {
			t.Fatal(err)
		}
		b, err := FingerprintTools(tsp7FingerprintTool(func(context.Context, types.ToolDescriptionOptions) string { return "two" }))
		if err != nil {
			t.Fatal(err)
		}
		if a["search"] != b["search"] {
			t.Fatalf("fingerprints differ: %q vs %q", a["search"], b["search"])
		}
	})
}

func TestTSPortCore7_ValidateToolContext(t *testing.T) {
	apiKeySchema := schema.NewSimpleJSONSchema(map[string]interface{}{
		"type": "object", "required": []string{"apiKey"},
		"properties": map[string]interface{}{"apiKey": map[string]interface{}{"type": "string"}},
	})
	// TS: packages/ai/src/generate-text/validate-tool-context.test.ts :: validateToolContext > returns the tool context as-is when no context schema is defined
	t.Run("no schema", func(t *testing.T) {
		toolContext := map[string]interface{}{"apiKey": 123}
		got, err := validateToolContext(&types.Tool{Name: "weather"}, "weather", toolContext)
		if err != nil {
			t.Fatal(err)
		}
		m, ok := got.(map[string]interface{})
		if !ok || reflect.ValueOf(m).Pointer() != reflect.ValueOf(toolContext).Pointer() {
			t.Fatalf("got %#v, want the same map", got)
		}
	})
	// TS: packages/ai/src/generate-text/validate-tool-context.test.ts :: validateToolContext > returns the validated tool context when the context schema matches
	t.Run("matching schema", func(t *testing.T) {
		got, err := validateToolContext(&types.Tool{Name: "weather", ContextSchema: apiKeySchema}, "weather", map[string]interface{}{"apiKey": "secret"})
		if err != nil || !reflect.DeepEqual(got, map[string]interface{}{"apiKey": "secret"}) {
			t.Fatalf("got %#v, err %v", got, err)
		}
	})
	// TS: packages/ai/src/generate-text/validate-tool-context.test.ts :: validateToolContext > throws TypeValidationError when the context schema validation fails
	t.Run("failing schema", func(t *testing.T) {
		_, err := validateToolContext(&types.Tool{Name: "weather", ContextSchema: apiKeySchema}, "weather", map[string]interface{}{"apiKey": 123})
		var ve *providererrors.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("err = %v (%T)", err, err)
		}
		if !reflect.DeepEqual(ve.Value, map[string]interface{}{"apiKey": 123}) || ve.Context == nil || ve.Context.Field != "tool context" || ve.Context.EntityName != "weather" {
			t.Fatalf("value = %#v, context = %+v", ve.Value, ve.Context)
		}
	})
}
