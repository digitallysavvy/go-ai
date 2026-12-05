package gladia

import (
	"errors"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Round 102 zoda: customVocabularyConfig.vocabulary is
// z.array(z.union([z.string(), z.object({value, intensity?, pronunciations?,
// language?})])) in gladiaTranscriptionModelOptionsSchema; the typed
// CustomVocabularyConfig.Vocabulary is []interface{}.

func r102zodaValidate(t *testing.T, value interface{}) error {
	t.Helper()
	return validateOptions(normalizeGladiaOptions(map[string]interface{}{"gladia": value}))
}

func TestR102zodaTypedVocabularyElements(t *testing.T) {
	typed := func(vocabulary ...interface{}) interface{} {
		return &TranscriptionModelOptions{CustomVocabularyConfig: &CustomVocabularyConfig{Vocabulary: vocabulary}}
	}
	obj := func(kv ...interface{}) map[string]interface{} {
		m := map[string]interface{}{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	valid := map[string]interface{}{
		"string":                typed("Gladia"),
		"object":                typed(obj("value", "Gladia", "intensity", 0.5, "pronunciations", []string{"gla-dia"}, "language", "en")),
		"typed string map":      typed(map[string]string{"value": "x"}),
		"null optional members": typed(obj("value", "x", "intensity", nil, "pronunciations", nil, "language", nil)),
		"mixed strings objects": typed("a", obj("value", "b")),
		"empty list":            &TranscriptionModelOptions{CustomVocabularyConfig: &CustomVocabularyConfig{Vocabulary: []interface{}{}}},
	}
	for name, value := range valid {
		if err := r102zodaValidate(t, value); err != nil {
			t.Errorf("valid %s: %v", name, err)
		}
	}
	invalid := map[string]interface{}{
		"number element":        typed(5),
		"null element":          typed(nil),
		"value not a string":    typed(obj("value", 5)),
		"value missing":         typed(obj("intensity", 1)),
		"intensity not number":  typed(obj("value", "x", "intensity", "high")),
		"pronunciation number":  typed(obj("value", "x", "pronunciations", []interface{}{1})),
		"pronunciations string": typed(obj("value", "x", "pronunciations", "p")),
		"language number":       typed(obj("value", "x", "language", 1)),
		"nested array":          typed([]interface{}{"x"}),
		"vocabulary missing":    &TranscriptionModelOptions{CustomVocabularyConfig: &CustomVocabularyConfig{}},
	}
	for name, value := range invalid {
		err := r102zodaValidate(t, value)
		var arg *providererrors.InvalidArgumentError
		if !errors.As(err, &arg) {
			t.Errorf("invalid %s: err = %v, want InvalidArgumentError", name, err)
		}
	}
}
