package providerutils

import "testing"

func TestTSExtractLines(t *testing.T) {
	two, three, ninetyNine, one := 2, 3, 99, 1
	for _, tc := range []struct {
		name       string // the TS title
		text       string
		start, end *int
		want       string
	}{
		// TS: packages/provider-utils/src/extract-lines.test.ts :: extractLines > returns the input unchanged when neither startLine nor endLine is set
		{"returns the input unchanged when neither startLine nor endLine is set", "a\nb\nc", nil, nil, "a\nb\nc"},
		// TS: packages/provider-utils/src/extract-lines.test.ts :: extractLines > slices a 1-based inclusive range from a \n file
		{"slices a 1-based inclusive range from a \\n file", "a\nb\nc\nd", &two, &three, "b\nc"},
		// TS: packages/provider-utils/src/extract-lines.test.ts :: extractLines > preserves \r\n line endings
		{"preserves \\r\\n line endings", "a\r\nb\r\nc\r\nd", &two, &three, "b\r\nc"},
		// TS: packages/provider-utils/src/extract-lines.test.ts :: extractLines > preserves \r line endings
		{"preserves \\r line endings", "a\rb\rc\rd", &two, &three, "b\rc"},
		// TS: packages/provider-utils/src/extract-lines.test.ts :: extractLines > treats endLine past EOF as the last line
		{"treats endLine past EOF as the last line", "a\nb\nc", &two, &ninetyNine, "b\nc"},
		// TS: packages/provider-utils/src/extract-lines.test.ts :: extractLines > defaults startLine to 1 when only endLine is set
		{"defaults startLine to 1 when only endLine is set", "a\nb\nc", nil, &two, "a\nb"},
		// TS: packages/provider-utils/src/extract-lines.test.ts :: extractLines > defaults endLine to the last line when only startLine is set
		{"defaults endLine to the last line when only startLine is set", "a\nb\nc", &two, nil, "b\nc"},
		// TS: packages/provider-utils/src/extract-lines.test.ts :: extractLines > returns input unchanged when there are no line breaks
		{"returns input unchanged when there are no line breaks", "one-liner", &one, &one, "one-liner"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExtractLines(tc.text, tc.start, tc.end); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTSWithUserAgentSuffix(t *testing.T) {
	// TS: packages/provider-utils/src/with-user-agent-suffix.test.ts :: withUserAgentSuffix > should create a new user-agent header when no existing user-agent exists
	t.Run("should create a new user-agent header when no existing user-agent exists", func(t *testing.T) {
		r := WithUserAgentSuffix(map[string]string{"content-type": "application/json", "authorization": "Bearer token123"}, "ai-sdk/0.0.0-test", "provider/test-openai")
		if r["user-agent"] != "ai-sdk/0.0.0-test provider/test-openai" || r["content-type"] != "application/json" || r["authorization"] != "Bearer token123" {
			t.Fatalf("got %v", r)
		}
	})
	// TS: packages/provider-utils/src/with-user-agent-suffix.test.ts :: withUserAgentSuffix > should append suffix parts to existing user-agent header
	t.Run("should append suffix parts to existing user-agent header", func(t *testing.T) {
		r := WithUserAgentSuffix(map[string]string{"user-agent": "TestApp/0.0.0-test", "accept": "application/json"}, "ai-sdk/0.0.0-test", "provider/test-anthropic")
		if r["user-agent"] != "TestApp/0.0.0-test ai-sdk/0.0.0-test provider/test-anthropic" || r["accept"] != "application/json" {
			t.Fatalf("got %v", r)
		}
	})
	// TS: packages/provider-utils/src/with-user-agent-suffix.test.ts :: withUserAgentSuffix > should automatically remove undefined entries from headers
	t.Run("should automatically remove undefined entries from headers", func(t *testing.T) {
		// A Go map cannot hold an undefined or null entry (documented in
		// WithUserAgentSuffix): the kept entries behave as in TS.
		r := WithUserAgentSuffix(map[string]string{"content-type": "application/json", "user-agent": "TestApp/0.0.0-test", "accept": "application/json"}, "ai-sdk/0.0.0-test")
		if r["user-agent"] != "TestApp/0.0.0-test ai-sdk/0.0.0-test" || r["content-type"] != "application/json" || r["accept"] != "application/json" {
			t.Fatalf("got %v", r)
		}
		if _, ok := r["authorization"]; ok {
			t.Fatal("authorization must be absent")
		}
	})
	// TS: packages/provider-utils/src/with-user-agent-suffix.test.ts :: withUserAgentSuffix > should preserve headers when given a Headers instance
	t.Run("should preserve headers when given a Headers instance (the Go-expressible half: mixed-case keys are lower-cased)", func(t *testing.T) {
		// A Go map has no Headers instance; the TS test checks that Authorization
		// and X-Custom come back as authorization and x-custom.
		r := WithUserAgentSuffix(map[string]string{"Authorization": "Bearer token123", "X-Custom": "value"}, "ai-sdk/0.0.0-test")
		if r["authorization"] != "Bearer token123" || r["x-custom"] != "value" || r["user-agent"] != "ai-sdk/0.0.0-test" {
			t.Fatalf("got %v", r)
		}
		if len(r) != 3 {
			t.Fatalf("mixed-case keys left in the result: %v", r)
		}
	})
	// TS: packages/provider-utils/src/with-user-agent-suffix.test.ts :: withUserAgentSuffix > should handle array header entries
	t.Run("should handle array header entries (the Go-expressible half: mixed-case keys)", func(t *testing.T) {
		r := WithUserAgentSuffix(map[string]string{"Authorization": "Bearer token123", "X-Feature": "alpha"}, "ai-sdk/0.0.0-test")
		if r["authorization"] != "Bearer token123" || r["x-feature"] != "alpha" || r["user-agent"] != "ai-sdk/0.0.0-test" || len(r) != 3 {
			t.Fatalf("got %v", r)
		}
	})
	// Go-only: an existing header spelt "User-Agent" is found after lower-casing.
	t.Run("an existing mixed-case User-Agent is found and extended", func(t *testing.T) {
		r := WithUserAgentSuffix(map[string]string{"User-Agent": "TestApp/1"}, "ai-sdk/0.0.0-test")
		if r["user-agent"] != "TestApp/1 ai-sdk/0.0.0-test" || len(r) != 1 {
			t.Fatalf("got %v", r)
		}
	})
}
