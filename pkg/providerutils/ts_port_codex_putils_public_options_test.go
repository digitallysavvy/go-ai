package providerutils_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providers/gemini"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

func codexPutilsPublicResponseHeaders(input http.Header) map[string]string {
	cause := &internalhttp.HTTPStatusError{StatusCode: http.StatusBadRequest, Headers: input}
	return providererrors.NewProviderError("example", 0, "", "", cause).ResponseHeaders
}

// TS: packages/provider-utils/src/normalize-headers.test.ts :: normalizeHeaders > returns empty object for undefined
func TestCodexPutilsPublicMissingHeaders(t *testing.T) {
	if got := codexPutilsPublicResponseHeaders(nil); !reflect.DeepEqual(got, map[string]string{}) {
		t.Fatalf("headers = %#v, want an empty record", got)
	}
}

// TS: packages/provider-utils/src/normalize-headers.test.ts :: normalizeHeaders > converts Headers instance to record
func TestCodexPutilsPublicHeaderInstance(t *testing.T) {
	authorization := tsPortFakeSecret("Bearer ", "token")
	headers := http.Header{"Authorization": {authorization}, "X-Feature": {"beta"}}
	want := map[string]string{"authorization": authorization, "x-feature": "beta"}
	got := codexPutilsPublicResponseHeaders(headers)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("converted headers = %#v, want %#v", got, want)
	}
}

// TS: packages/provider-utils/src/normalize-headers.test.ts :: normalizeHeaders > handles empty Headers instance
func TestCodexPutilsPublicEmptyHeaderInstance(t *testing.T) {
	got := codexPutilsPublicResponseHeaders(http.Header{})
	if !reflect.DeepEqual(got, map[string]string{}) {
		t.Fatalf("converted headers = %#v, want an empty record", got)
	}
}

// TS: packages/provider-utils/src/normalize-headers.test.ts :: normalizeHeaders > converts plain record and filters nullish values
func TestCodexPutilsPublicFiltersAbsentHeaders(t *testing.T) {
	authorization := tsPortFakeSecret("Bearer ", "token")
	input := http.Header{"Authorization": {authorization}, "X-Feature": nil, "Content-Type": {"application/json"}}
	want := map[string]string{"authorization": authorization, "content-type": "application/json"}
	got := codexPutilsPublicResponseHeaders(input)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("headers = %#v, want %#v", got, want)
	}
}

// TS: packages/provider-utils/src/normalize-headers.test.ts :: normalizeHeaders > converts uppercase keys to lowercase
func TestCodexPutilsPublicUppercaseHeaders(t *testing.T) {
	input := map[string]string{"CONTENT-TYPE": "application/json", "X-CUSTOM-HEADER": "test-value"}
	want := map[string]string{"content-type": "application/json", "x-custom-header": "test-value"}
	got, err := harnessutil.NormalizeHeaders(input)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("headers = %#v, %v, want %#v", got, err, want)
	}
}

type codexPutilsOptionsTransport func(*http.Request) (*http.Response, error)

func (rt codexPutilsOptionsTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return rt(r)
}

func codexPutilsInvalidSecondNamespace() map[string]any {
	return map[string]any{"thinkingConfig": map[string]any{"thinkingBudget": "invalid"}}
}

func TestCodexPutilsPublicGeminiFirstOptions(t *testing.T) {
	for _, tc := range []struct {
		name, cachedContent string
		options             map[string]any
	}{
		{"first-present", "second", map[string]any{"second": map[string]any{"cachedContent": "second"}, "third": map[string]any{"cachedContent": "third"}}},
		{"empty-present", "", map[string]any{"first": map[string]any{}, "second": map[string]any{"cachedContent": "second"}}},
		// TS: packages/provider-utils/src/resolve-provider-options.test.ts :: resolveProviderOptions > first > does not validate namespaces after the first present one
		{"skip-invalid-later", "first", map[string]any{"first": map[string]any{"cachedContent": "first"}, "second": codexPutilsInvalidSecondNamespace()}},
		{"no-matching-key", "", map[string]any{"other": map[string]any{"cachedContent": "other"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent map[string]any
			calls := 0
			client := internalhttp.NewClient(internalhttp.Config{
				BaseURL: "https://example.com",
				HTTPClient: &http.Client{Transport: codexPutilsOptionsTransport(func(req *http.Request) (*http.Response, error) {
					defer func() { _ = req.Body.Close() }()
					calls++
					if err := json.NewDecoder(req.Body).Decode(&sent); err != nil {
						return nil, err
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader(`{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`)),
					}, nil
				})},
			})
			model := gemini.NewLanguageModel(gemini.Config{
				ProviderName: "google", ProviderOptionsKeys: []string{"first", "second", "third"},
				Client: client, GeneratePath: func(string) string { return "/generate" },
			}, "gemini-2.5-flash")
			if _, err := model.DoGenerate(t.Context(), &provider.GenerateOptions{ProviderOptions: tc.options}); err != nil {
				t.Fatal(err)
			}
			got, has := sent["cachedContent"]
			if calls != 1 || has != (tc.cachedContent != "") || (has && got != tc.cachedContent) {
				t.Fatalf("calls = %d, cachedContent = %#v (present %t), want one request and %q", calls, got, has, tc.cachedContent)
			}
		})
	}
}

func TestCodexPutilsPublicGeminiRejectsInvalidSelectedOptions(t *testing.T) {
	client := internalhttp.NewClient(internalhttp.Config{
		BaseURL: "https://example.com",
		HTTPClient: &http.Client{Transport: codexPutilsOptionsTransport(func(req *http.Request) (*http.Response, error) {
			_ = req.Body.Close()
			t.Error("invalid numeric member in the selected provider options reached the transport")
			return nil, errors.New("unexpected request")
		})},
	})
	model := gemini.NewLanguageModel(gemini.Config{
		ProviderName: "google", ProviderOptionsKeys: []string{"first", "second"},
		Client: client, GeneratePath: func(string) string { return "/generate" },
	}, "gemini-2.5-flash")
	_, err := model.DoGenerate(t.Context(), &provider.GenerateOptions{
		ProviderOptions: map[string]any{"second": codexPutilsInvalidSecondNamespace()},
	})
	var invalid *providererrors.InvalidArgumentError
	if !errors.As(err, &invalid) || invalid.Field != "providerOptions" || invalid.Message != "invalid second provider options" || invalid.Cause == nil || !strings.Contains(invalid.Cause.Error(), "thinkingConfig.thinkingBudget") {
		t.Fatalf("error = %v (%T), want InvalidArgumentError for second provider options", err, err)
	}
}

func TestCodexPutilsPublicOpenAICompatibleOptionsMerge(t *testing.T) {
	got, warnings := providerutils.ResolveOpenAICompatibleProviderOptions("third", map[string]any{
		"openaiCompatible": map[string]any{"a": "first", "b": 1},
		"third":            map[string]any{"a": "third"},
	})
	want := map[string]any{"a": "third", "b": float64(1)}
	if !reflect.DeepEqual(got, want) || len(warnings) != 0 {
		t.Fatalf("options = %#v, warnings = %#v, want %#v and no warnings", got, warnings, want)
	}
}

func TestCodexPutilsPublicOptionsDeduplicateValidation(t *testing.T) {
	calls := 0
	options := map[string]any{"first": map[string]any{"a": "first"}}
	schema := providerutils.OptionSchema{"a": func(path string, value any) error {
		calls++
		if path != "a" || value != "first" {
			t.Fatalf("validation got %q, %#v, want a=first", path, value)
		}
		return nil
	}}
	if err := providerutils.ParseProviderOptionKeys(options, schema, "first", "first"); err != nil || calls != 1 {
		t.Fatalf("validation ran %d times, error = %v, want once with no error", calls, err)
	}
}

func TestCodexPutilsPublicOpenAICompatibleNoNamespace(t *testing.T) {
	got, warnings := providerutils.ResolveOpenAICompatibleProviderOptions("first", map[string]any{
		"other": map[string]any{"a": "other"},
	})
	if len(got) != 0 || len(warnings) != 0 {
		t.Fatalf("options = %#v, warnings = %#v, want an empty resolution", got, warnings)
	}
}

func TestCodexPutilsPublicMergeValidationRejectsInvalidMember(t *testing.T) {
	options := map[string]any{"second": map[string]any{"b": "invalid"}}
	schema := providerutils.OptionSchema{"b": providerutils.OptNumber}
	err := providerutils.ParseProviderOptionKeys(options, schema, "first", "second")
	var invalid *providererrors.InvalidArgumentError
	if !errors.As(err, &invalid) || invalid.Field != "providerOptions" || invalid.Message != "invalid second provider options" || invalid.Cause == nil || !strings.Contains(invalid.Cause.Error(), "expected number, received string (at b)") {
		t.Fatalf("error = %v (%T), want InvalidArgumentError for second provider options", err, err)
	}
}
