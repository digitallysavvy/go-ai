package ai

import (
	"math"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

func TestTSPortCodexSmallCosine(t *testing.T) {
	for _, tc := range []struct {
		name      string
		pairs     [][2][]float64
		want      []float64
		tolerance float64
		wantError bool
	}{
		// TS: packages/ai/src/util/cosine-similarity.test.ts :: should calculate cosine similarity correctly
		{"Positive", [][2][]float64{{{1, 2, 3}, {4, 5, 6}}}, []float64{0.9746318461970762}, 0.000005, false},
		// TS: packages/ai/src/util/cosine-similarity.test.ts :: should calculate negative cosine similarity correctly
		{"Negative", [][2][]float64{{{1, 0}, {-1, 0}}}, []float64{-1}, 0.000005, false},
		// TS: packages/ai/src/util/cosine-similarity.test.ts :: should throw an error when vectors have different lengths
		{"DifferentLengths", [][2][]float64{{{1, 2, 3}, {4, 5}}}, nil, 0, true},
		// TS: packages/ai/src/util/cosine-similarity.test.ts :: should give 0 when one of the vectors is a zero vector
		{"ZeroVector", [][2][]float64{{{0, 1, 2}, {0, 0, 0}}, {{0, 0, 0}, {0, 1, 2}}}, []float64{0, 0}, 0, false},
		// TS: packages/ai/src/util/cosine-similarity.test.ts :: should handle vectors with very small magnitudes
		{"SmallMagnitudes", [][2][]float64{{{1e-10, 0, 0}, {2e-10, 0, 0}}, {{1e-10, 0, 0}, {-1e-10, 0, 0}}}, []float64{1, -1}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i, pair := range tc.pairs {
				got, err := CosineSimilarity(pair[0], pair[1])
				if tc.wantError {
					if err == nil {
						t.Error("different lengths must return an error")
					}
					continue
				}
				if err != nil || math.IsNaN(got) || math.Abs(got-tc.want[i]) > tc.tolerance {
					t.Errorf("cosine %v = %g, %v, want %g", pair, got, err, tc.want[i])
				}
			}
		})
	}
}

func TestTSPortCodexSmallTextDataURL(t *testing.T) {
	for _, tc := range []struct {
		name   string
		prefix string
		cases  [][2]string
	}{
		// TS: packages/ai/src/util/data-url.test.ts :: getTextFromDataUrl > decodes a base64 text data URL
		{"Base64", "data:text/plain;base64,", [][2]string{{"aGk=", "hi"}}},
		// TS: packages/ai/src/util/data-url.test.ts :: getTextFromDataUrl > decodes UTF-8 %s
		{"UTF8", "data:text/plain;charset=utf-8;base64,", [][2]string{
			{"Y2Fmw6k=", "café"}, {"5pel5pys6Kqe", "日本語"}, {"ZW1vamkg8J+Zgg==", "emoji 🙂"},
			{"Q2FmZcyB", "Cafe\u0301"}, {"Zmlyc3QgbGluZQpjYWbDqQrml6XmnKzoqp4g8J+Zgg==", "first line\ncafé\n日本語 🙂"},
		}},
		// TS: packages/ai/src/util/data-url.test.ts :: getTextFromDataUrl > decodes text using a non-UTF-8 declared charset
		{"Latin1", "data:text/plain;charset=iso-8859-1;base64,", [][2]string{{"Y2Fm6Q==", "café"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, pair := range tc.cases {
				got, err := GetTextFromDataURL(tc.prefix + pair[0])
				if err != nil || got != pair[1] {
					t.Errorf("%s = %q, %v, want %q", pair[0], got, err, pair[1])
				}
			}
		})
	}
}

func TestTSPortCodexSmallMergeObjects(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cases [][3]string
	}{
		// TS: packages/ai/src/util/merge-objects.test.ts :: mergeObjects > should deeply merge nested objects
		{"DeepObjects", [][3]string{{`{"a":1,"b":{"c":2,"d":3}}`, `{"b":{"c":4,"e":5}}`, `{"a":1,"b":{"c":4,"d":3,"e":5}}`}}},
		// TS: packages/ai/src/util/merge-objects.test.ts :: mergeObjects > should replace arrays instead of merging them
		{"ReplaceArrays", [][3]string{{`{"a":[1,2,3],"b":2}`, `{"a":[4,5]}`, `{"a":[4,5],"b":2}`}}},
		// TS: packages/ai/src/util/merge-objects.test.ts :: mergeObjects > should handle null and undefined values
		{"NullAndUndefined", [][3]string{{`{"a":1,"b":null}`, `{"a":null,"b":2}`, `{"a":null,"b":2}`}}},
		// TS: packages/ai/src/util/merge-objects.test.ts :: mergeObjects > should handle complex nested structures
		{"Complex", [][3]string{{
			`{"a":1,"b":{"c":[1,2,3],"d":{"e":4,"f":5}}}`,
			`{"b":{"c":[4,5],"d":{"f":6,"g":7}},"h":8}`,
			`{"a":1,"b":{"c":[4,5],"d":{"e":4,"f":6,"g":7}},"h":8}`,
		}}},
		// TS: packages/ai/src/util/merge-objects.test.ts :: mergeObjects > should handle empty objects
		{"EmptyObjects", [][3]string{{`{}`, `{"a":1}`, `{"a":1}`}, {`{"a":1}`, `{}`, `{"a":1}`}}},
		// TS: packages/ai/src/util/merge-objects.test.ts :: mergeObjects > should handle undefined inputs
		{"UndefinedInputs", [][3]string{{"", "", ""}, {`{"a":1}`, "", `{"a":1}`}, {"", `{"b":2}`, `{"b":2}`}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parse := func(s string) map[string]interface{} {
				if s == "" {
					return nil
				}
				return tsPC14JSON(t, s).(map[string]interface{})
			}
			for _, row := range tc.cases {
				want := parse(row[2])
				if got := prompt.MergeProviderOptions(parse(row[0]), parse(row[1])); !reflect.DeepEqual(got, want) {
					t.Errorf("merged provider options = %#v, want %#v", got, want)
				}
				// UI metadata reaches the merge only when both values exist.
				if row[0] != "" && row[1] != "" {
					if got := mergeUIMaps(parse(row[0]), parse(row[1])); !reflect.DeepEqual(got, want) {
						t.Errorf("merged UI metadata = %#v, want %#v", got, want)
					}
				}
			}
		})
	}
}
