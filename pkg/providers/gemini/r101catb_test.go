package gemini

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS z.array(z.enum([...])) rejects a null element.
func TestR101catbResponseModalitiesNullElementRejected(t *testing.T) {
	for name, list := range map[string]interface{}{
		"interface": []interface{}{"TEXT", nil},
		"only nil":  []interface{}{nil},
	} {
		if err := checkLanguageModelOptions(map[string]interface{}{"responseModalities": list}); err == nil {
			t.Errorf("%s: null element accepted", name)
		}
	}
	if err := checkLanguageModelOptions(map[string]interface{}{"responseModalities": []interface{}{"TEXT"}}); err != nil {
		t.Fatal(err)
	}
}

// TS parseProviderOptions parses any non-null namespace value: a string, a
// number or an array fails with InvalidArgumentError, and a null value is
// skipped (the next namespace is consulted).
func TestR101catbNonObjectProviderOptionsNamespaceFails(t *testing.T) {
	m := makeTestModel("gemini-2.5-flash")
	for name, v := range map[string]interface{}{
		"string": "flex",
		"number": 3,
		"array":  []interface{}{"a"},
		"bool":   true,
	} {
		t.Run(name, func(t *testing.T) {
			_, _, _, err := m.buildRequest(context.Background(), &provider.GenerateOptions{
				ProviderOptions: map[string]interface{}{"google": v},
			}, false)
			var ia *providererrors.InvalidArgumentError
			if !errors.As(err, &ia) || ia.Field != "providerOptions" {
				t.Fatalf("err = %v, want InvalidArgumentError for providerOptions", err)
			}
		})
	}
	_, _, _, err := m.buildRequest(context.Background(), &provider.GenerateOptions{
		ProviderOptions: map[string]interface{}{"google": nil},
	}, false)
	if err != nil {
		t.Fatalf("null namespace: %v", err)
	}
}

// JS /(^|[/.])gemini-pro(?:-vision)?$/i: U+017F does not fold to s (no u flag),
// so "gemini-pro-viſion" is not the legacy vision model.
func TestR101catbLegacyProVisionDoesNotFoldLongS(t *testing.T) {
	if GetModelCapabilities("gemini-pro-vision").SupportsGemini2Tools {
		t.Error("gemini-pro-vision is pre-Gemini 2")
	}
	if GetModelCapabilities("models/gemini-PRO-VISION").SupportsGemini2Tools {
		t.Error("case-insensitive match lost")
	}
	if !GetModelCapabilities("gemini-pro-viſion").SupportsGemini2Tools {
		t.Error("U+017F must not match s")
	}
}
