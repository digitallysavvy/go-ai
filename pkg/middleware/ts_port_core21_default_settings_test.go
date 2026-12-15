package middleware

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

const core21DS = "packages/ai/src/middleware/default-settings-middleware.test.ts"

// core21BaseParams is BASE_PARAMS of the TS file (one user text message).
func core21BaseParams() *provider.GenerateOptions {
	return &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello, world!"}}},
	}}}
}

func core21DSTransform(t *testing.T, settings, params *provider.GenerateOptions) *provider.GenerateOptions {
	t.Helper()
	mw := DefaultSettingsMiddleware(settings)
	res, err := mw.TransformParams(context.Background(), "generate", params, &testutil.MockLanguageModel{})
	if err != nil {
		t.Fatalf("TransformParams: %v", err)
	}
	return res
}

func core21F(v float64) *float64 { return &v }
func core21I(v int) *int         { return &v }

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > transformParams > should apply default settings
func TestTSPortCore21DefaultSettingsApply(t *testing.T) {
	res := core21DSTransform(t, &provider.GenerateOptions{Temperature: core21F(0.7)}, core21BaseParams())
	if res.Temperature == nil || *res.Temperature != 0.7 {
		t.Fatalf("temperature = %v, want 0.7", res.Temperature)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > transformParams > should give precedence to user-provided settings
func TestTSPortCore21DefaultSettingsUserPrecedence(t *testing.T) {
	p := core21BaseParams()
	p.Temperature = core21F(0.5)
	res := core21DSTransform(t, &provider.GenerateOptions{Temperature: core21F(0.7)}, p)
	if res.Temperature == nil || *res.Temperature != 0.5 {
		t.Fatalf("temperature = %v, want 0.5", res.Temperature)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > transformParams > should merge provider metadata with default settings
func TestTSPortCore21DefaultSettingsMergeProviderMetadata(t *testing.T) {
	res := core21DSTransform(t, &provider.GenerateOptions{
		Temperature: core21F(0.7),
		ProviderOptions: map[string]interface{}{
			"anthropic": map[string]interface{}{"cacheControl": map[string]interface{}{"type": "ephemeral"}},
		},
	}, core21BaseParams())
	if res.Temperature == nil || *res.Temperature != 0.7 {
		t.Fatalf("temperature = %v, want 0.7", res.Temperature)
	}
	want := map[string]interface{}{
		"anthropic": map[string]interface{}{"cacheControl": map[string]interface{}{"type": "ephemeral"}},
	}
	if !reflect.DeepEqual(res.ProviderOptions, want) {
		t.Fatalf("providerOptions = %#v, want %#v", res.ProviderOptions, want)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > transformParams > should merge complex provider metadata objects
func TestTSPortCore21DefaultSettingsMergeComplexProviderMetadata(t *testing.T) {
	p := core21BaseParams()
	p.ProviderOptions = map[string]interface{}{
		"anthropic": map[string]interface{}{
			"feature":      map[string]interface{}{"enabled": false},
			"otherSetting": "value",
		},
	}
	res := core21DSTransform(t, &provider.GenerateOptions{ProviderOptions: map[string]interface{}{
		"anthropic": map[string]interface{}{
			"cacheControl": map[string]interface{}{"type": "ephemeral"},
			"feature":      map[string]interface{}{"enabled": true},
		},
		"openai": map[string]interface{}{
			"logit_bias": map[string]interface{}{"50256": -100},
		},
	}}, p)
	want := map[string]interface{}{
		"anthropic": map[string]interface{}{
			"cacheControl": map[string]interface{}{"type": "ephemeral"},
			"feature":      map[string]interface{}{"enabled": false},
			"otherSetting": "value",
		},
		"openai": map[string]interface{}{
			"logit_bias": map[string]interface{}{"50256": -100},
		},
	}
	if !reflect.DeepEqual(res.ProviderOptions, want) {
		t.Fatalf("providerOptions = %#v, want %#v", res.ProviderOptions, want)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > transformParams > should handle nested provider metadata objects correctly
func TestTSPortCore21DefaultSettingsNestedProviderMetadata(t *testing.T) {
	p := core21BaseParams()
	p.ProviderOptions = map[string]interface{}{
		"anthropic": map[string]interface{}{"tools": map[string]interface{}{
			"retrieval": map[string]interface{}{"enabled": false},
			"code":      map[string]interface{}{"enabled": true},
		}},
	}
	res := core21DSTransform(t, &provider.GenerateOptions{ProviderOptions: map[string]interface{}{
		"anthropic": map[string]interface{}{"tools": map[string]interface{}{
			"retrieval": map[string]interface{}{"enabled": true},
			"math":      map[string]interface{}{"enabled": true},
		}},
	}}, p)
	want := map[string]interface{}{
		"anthropic": map[string]interface{}{"tools": map[string]interface{}{
			"retrieval": map[string]interface{}{"enabled": false},
			"math":      map[string]interface{}{"enabled": true},
			"code":      map[string]interface{}{"enabled": true},
		}},
	}
	if !reflect.DeepEqual(res.ProviderOptions, want) {
		t.Fatalf("providerOptions = %#v, want %#v", res.ProviderOptions, want)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > temperature > should keep 0 if settings.temperature is not set
func TestTSPortCore21DefaultSettingsKeepZeroTemperature(t *testing.T) {
	p := core21BaseParams()
	p.Temperature = core21F(0)
	res := core21DSTransform(t, &provider.GenerateOptions{}, p)
	if res.Temperature == nil || *res.Temperature != 0 {
		t.Fatalf("temperature = %v, want 0", res.Temperature)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > temperature > should use default temperature if param temperature is undefined
func TestTSPortCore21DefaultSettingsUndefinedTemperatureUsesDefault(t *testing.T) {
	// Go: an unset (nil) pointer is the undefined of the TS case.
	p := core21BaseParams()
	p.Temperature = nil
	res := core21DSTransform(t, &provider.GenerateOptions{Temperature: core21F(0.7)}, p)
	if res.Temperature == nil || *res.Temperature != 0.7 {
		t.Fatalf("temperature = %v, want 0.7", res.Temperature)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > temperature > should use param temperature by default
func TestTSPortCore21DefaultSettingsParamTemperature(t *testing.T) {
	p := core21BaseParams()
	p.Temperature = core21F(0.9)
	res := core21DSTransform(t, &provider.GenerateOptions{Temperature: core21F(0.7)}, p)
	if res.Temperature == nil || *res.Temperature != 0.9 {
		t.Fatalf("temperature = %v, want 0.9", res.Temperature)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > other settings > should apply default maxOutputTokens
func TestTSPortCore21DefaultSettingsDefaultMaxOutputTokens(t *testing.T) {
	res := core21DSTransform(t, &provider.GenerateOptions{MaxTokens: core21I(100)}, core21BaseParams())
	if res.MaxTokens == nil || *res.MaxTokens != 100 {
		t.Fatalf("maxOutputTokens = %v, want 100", res.MaxTokens)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > other settings > should prioritize param maxOutputTokens
func TestTSPortCore21DefaultSettingsParamMaxOutputTokens(t *testing.T) {
	p := core21BaseParams()
	p.MaxTokens = core21I(50)
	res := core21DSTransform(t, &provider.GenerateOptions{MaxTokens: core21I(100)}, p)
	if res.MaxTokens == nil || *res.MaxTokens != 50 {
		t.Fatalf("maxOutputTokens = %v, want 50", res.MaxTokens)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > other settings > should apply default stopSequences
func TestTSPortCore21DefaultSettingsDefaultStopSequences(t *testing.T) {
	res := core21DSTransform(t, &provider.GenerateOptions{StopSequences: []string{"stop"}}, core21BaseParams())
	if !reflect.DeepEqual(res.StopSequences, []string{"stop"}) {
		t.Fatalf("stopSequences = %v, want [stop]", res.StopSequences)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > other settings > should prioritize param stopSequences
func TestTSPortCore21DefaultSettingsParamStopSequences(t *testing.T) {
	p := core21BaseParams()
	p.StopSequences = []string{"end"}
	res := core21DSTransform(t, &provider.GenerateOptions{StopSequences: []string{"stop"}}, p)
	if !reflect.DeepEqual(res.StopSequences, []string{"end"}) {
		t.Fatalf("stopSequences = %v, want [end]", res.StopSequences)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > other settings > should apply default topP
func TestTSPortCore21DefaultSettingsDefaultTopP(t *testing.T) {
	res := core21DSTransform(t, &provider.GenerateOptions{TopP: core21F(0.9)}, core21BaseParams())
	if res.TopP == nil || *res.TopP != 0.9 {
		t.Fatalf("topP = %v, want 0.9", res.TopP)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > other settings > should prioritize param topP
func TestTSPortCore21DefaultSettingsParamTopP(t *testing.T) {
	p := core21BaseParams()
	p.TopP = core21F(0.5)
	res := core21DSTransform(t, &provider.GenerateOptions{TopP: core21F(0.9)}, p)
	if res.TopP == nil || *res.TopP != 0.5 {
		t.Fatalf("topP = %v, want 0.5", res.TopP)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > headers > should merge headers
func TestTSPortCore21DefaultSettingsMergeHeaders(t *testing.T) {
	p := core21BaseParams()
	p.Headers = map[string]string{"X-Custom-Header": "test2"}
	res := core21DSTransform(t, &provider.GenerateOptions{
		Headers: map[string]string{"X-Custom-Header": "test", "X-Another-Header": "test2"},
	}, p)
	want := map[string]string{"X-Custom-Header": "test2", "X-Another-Header": "test2"}
	if !reflect.DeepEqual(res.Headers, want) {
		t.Fatalf("headers = %v, want %v", res.Headers, want)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > headers > should handle empty default headers
func TestTSPortCore21DefaultSettingsEmptyDefaultHeaders(t *testing.T) {
	p := core21BaseParams()
	p.Headers = map[string]string{"X-Param-Header": "param"}
	res := core21DSTransform(t, &provider.GenerateOptions{Headers: map[string]string{}}, p)
	if want := map[string]string{"X-Param-Header": "param"}; !reflect.DeepEqual(res.Headers, want) {
		t.Fatalf("headers = %v, want %v", res.Headers, want)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > headers > should handle empty param headers
func TestTSPortCore21DefaultSettingsEmptyParamHeaders(t *testing.T) {
	p := core21BaseParams()
	p.Headers = map[string]string{}
	res := core21DSTransform(t, &provider.GenerateOptions{Headers: map[string]string{"X-Default-Header": "default"}}, p)
	if want := map[string]string{"X-Default-Header": "default"}; !reflect.DeepEqual(res.Headers, want) {
		t.Fatalf("headers = %v, want %v", res.Headers, want)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > headers > should handle both headers being undefined
func TestTSPortCore21DefaultSettingsBothHeadersUndefined(t *testing.T) {
	res := core21DSTransform(t, &provider.GenerateOptions{}, core21BaseParams())
	if res.Headers != nil {
		t.Fatalf("headers = %v, want nil (undefined)", res.Headers)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > providerOptions > should handle empty default providerOptions
func TestTSPortCore21DefaultSettingsEmptyDefaultProviderOptions(t *testing.T) {
	p := core21BaseParams()
	p.ProviderOptions = map[string]interface{}{"openai": map[string]interface{}{"user": "param-user"}}
	res := core21DSTransform(t, &provider.GenerateOptions{ProviderOptions: map[string]interface{}{}}, p)
	want := map[string]interface{}{"openai": map[string]interface{}{"user": "param-user"}}
	if !reflect.DeepEqual(res.ProviderOptions, want) {
		t.Fatalf("providerOptions = %#v, want %#v", res.ProviderOptions, want)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > providerOptions > should handle empty param providerOptions
func TestTSPortCore21DefaultSettingsEmptyParamProviderOptions(t *testing.T) {
	p := core21BaseParams()
	p.ProviderOptions = map[string]interface{}{}
	res := core21DSTransform(t, &provider.GenerateOptions{ProviderOptions: map[string]interface{}{
		"anthropic": map[string]interface{}{"user": "default-user"},
	}}, p)
	want := map[string]interface{}{"anthropic": map[string]interface{}{"user": "default-user"}}
	if !reflect.DeepEqual(res.ProviderOptions, want) {
		t.Fatalf("providerOptions = %#v, want %#v", res.ProviderOptions, want)
	}
}

// TS: packages/ai/src/middleware/default-settings-middleware.test.ts :: defaultSettingsMiddleware > providerOptions > should handle both providerOptions being undefined
func TestTSPortCore21DefaultSettingsBothProviderOptionsUndefined(t *testing.T) {
	res := core21DSTransform(t, &provider.GenerateOptions{}, core21BaseParams())
	if res.ProviderOptions != nil {
		t.Fatalf("providerOptions = %#v, want nil (undefined)", res.ProviderOptions)
	}
}
