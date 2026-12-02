package deepgram

import "testing"

// needsWarningEscape is true for every unsafe rune (ASCII and C1 controls,
// U+2028, U+2029) and false for text that is safe, including bytes that are
// not valid UTF-8. (Kills needsWarningEscape `r != utf8.RuneError` -> `==`.)
func TestR113mutNeedsWarningEscape(t *testing.T) {
	cases := map[string]bool{
		"":           false,
		"plain text": false,
		"café 世":     false,
		"a\nb":       true,
		"a\rb":       true,
		"a\tb":       true,
		"a\x00b":     true,
		"a\x7fb":     true,
		"a\u0085b":   true, // C1
		"a b":        true,
		"a b":        true,
		"a\xffb":     false, // invalid UTF-8 alone
		"a\xc3":      false, // truncated sequence
		"a\xffb\nc":  true,
		"�":          false, // a real U+FFFD
	}
	for in, want := range cases {
		if got := needsWarningEscape(in); got != want {
			t.Errorf("needsWarningEscape(%q) = %v, want %v", in, got, want)
		}
	}
}
