package ai

import (
	"reflect"
	"testing"
)

// Ports of packages/ai/src/util/split-array.test.ts (ai@7.0.187). Go has no
// separate splitArray: embedMany splits its inputs with splitByEmbeddingLimits
// (embed_many_batching.go), here called with only the per-call count limit
// (maxInputBytesPerCall 0 = unlimited) so it is TS splitArray(values, size).
// The TS number arrays become the strings "1".."5" (the Go function splits
// []string); the expected chunks are the TS ones with the same elements.
func TestTSPortCore15_SplitArray(t *testing.T) {
	cases := []struct {
		name   string
		values []string
		size   int
		want   [][]string
	}{
		// TS: packages/ai/src/util/split-array.test.ts :: should split an array into chunks of the specified size
		{"should split an array into chunks of the specified size", []string{"1", "2", "3", "4", "5"}, 2, [][]string{{"1", "2"}, {"3", "4"}, {"5"}}},
		// TS: packages/ai/src/util/split-array.test.ts :: should return an empty array when the input array is empty
		{"should return an empty array when the input array is empty", []string{}, 2, [][]string{}},
		// TS: packages/ai/src/util/split-array.test.ts :: should return the original array when the chunk size is greater than the array length
		{"should return the original array when the chunk size is greater than the array length", []string{"1", "2", "3"}, 5, [][]string{{"1", "2", "3"}}},
		// TS: packages/ai/src/util/split-array.test.ts :: should return the original array when the chunk size is equal to the array length
		{"should return the original array when the chunk size is equal to the array length", []string{"1", "2", "3"}, 3, [][]string{{"1", "2", "3"}}},
		// TS: packages/ai/src/util/split-array.test.ts :: should handle chunk size of 1 correctly
		{"should handle chunk size of 1 correctly", []string{"1", "2", "3"}, 1, [][]string{{"1"}, {"2"}, {"3"}}},
		// TS: packages/ai/src/util/split-array.test.ts :: should handle non-integer chunk size by flooring the size
		// (the TS case calls splitArray(array, Math.floor(2.5)), i.e. size 2; Go sizes are ints)
		{"should handle non-integer chunk size by flooring the size", []string{"1", "2", "3", "4", "5"}, 2, [][]string{{"1", "2"}, {"3", "4"}, {"5"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := splitByEmbeddingLimits(tc.values, tc.size, 0); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("splitByEmbeddingLimits(%v, %d, 0) = %v, want %v", tc.values, tc.size, got, tc.want)
			}
		})
	}
}
