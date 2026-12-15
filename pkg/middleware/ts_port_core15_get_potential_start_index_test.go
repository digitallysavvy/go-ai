package middleware

import "testing"

// Ports of packages/ai/src/util/get-potential-start-index.test.ts (ai@7.0.187)
// against the unexported getPotentialStartIndex. TS returns null for "no
// match"; Go returns -1. All inputs are ASCII, so Go byte indexes equal the TS
// UTF-16 indexes.
func TestTSPortCore15_GetPotentialStartIndex(t *testing.T) {
	cases := []struct {
		name         string
		text, search string
		want         int
	}{
		// TS: packages/ai/src/util/get-potential-start-index.test.ts :: getPotentialStartIndex > should return null when searchedText is empty
		{"should return null when searchedText is empty", "1234567890", "", -1},
		// TS: packages/ai/src/util/get-potential-start-index.test.ts :: getPotentialStartIndex > should return null when searchedText is not in text
		{"should return null when searchedText is not in text", "1234567890", "a", -1},
		// TS: packages/ai/src/util/get-potential-start-index.test.ts :: getPotentialStartIndex > should return index when searchedText is in text
		{"should return index when searchedText is in text", "1234567890", "1234567890", 0},
		// TS: packages/ai/src/util/get-potential-start-index.test.ts :: getPotentialStartIndex > should return index when searchedText might start in text
		{"should return index when searchedText might start in text", "1234567890", "0123", 9},
		// TS: packages/ai/src/util/get-potential-start-index.test.ts :: getPotentialStartIndex > should return index when searchedText might start in text #2
		{"should return index when searchedText might start in text #2", "1234567890", "90123", 8},
		// TS: packages/ai/src/util/get-potential-start-index.test.ts :: getPotentialStartIndex > should return index when searchedText might start in text #3
		{"should return index when searchedText might start in text #3", "1234567890", "890123", 7},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := getPotentialStartIndex(tc.text, tc.search); got != tc.want {
				t.Errorf("getPotentialStartIndex(%q, %q) = %d, want %d", tc.text, tc.search, got, tc.want)
			}
		})
	}
}
