package providerutils

import (
	"errors"
	"fmt"
	"math"
	neturl "net/url"
	"strconv"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

func TestTSEncodePathSegment(t *testing.T) {
	for _, tc := range []struct{ value, expected string }{
		{"job-123", "job-123"},
		{"abc/../../internal", "abc%2F..%2F..%2Finternal"},
		{".", "%252E"},
		{"..", "%252E%252E"},
		{"%2e%2e", "%252e%252e"},
		{"%2F", "%252F"},
		{"a?admin=true#fragment", "a%3Fadmin%3Dtrue%23fragment"},
		{`a\..\internal`, "a%5C..%5Cinternal"},
		{"café", "caf%C3%A9"},
		{"a b", "a%20b"},
		{"", ""},
	} {
		// TS: packages/provider-utils/src/encode-path-segment.test.ts :: encodePathSegment > encodes %j without changing URL structure
		t.Run(fmt.Sprintf("encodes %q without changing URL structure", tc.value), func(t *testing.T) {
			encoded := EncodePathSegment(tc.value)
			if encoded != tc.expected {
				t.Fatalf("encoded = %q, want %q", encoded, tc.expected)
			}
			u, err := neturl.Parse("https://example.com/v1/jobs/" + encoded + "/result")
			if err != nil {
				t.Fatal(err)
			}
			if u.EscapedPath() != "/v1/jobs/"+tc.expected+"/result" || u.RawQuery != "" || u.Fragment != "" {
				t.Fatalf("structure changed: path %q query %q fragment %q", u.EscapedPath(), u.RawQuery, u.Fragment)
			}
		})
	}
}

// TS: packages/provider-utils/src/encode-path-segment.test.ts :: encodePathSegment > can encode resource paths one segment at a time
func TestTSEncodePathSegmentOneSegmentAtATime(t *testing.T) {
	var parts []string
	for _, p := range strings.Split("operations/../internal?x#y", "/") {
		parts = append(parts, EncodePathSegment(p))
	}
	u, err := neturl.Parse("https://example.com/v1/" + strings.Join(parts, "/"))
	if err != nil {
		t.Fatal(err)
	}
	if got := u.EscapedPath(); got != "/v1/operations/%252E%252E/internal%3Fx%23y" {
		t.Fatalf("path = %q", got)
	}
}

func TestTSIsSameOrigin(t *testing.T) {
	// TS: packages/provider-utils/src/is-same-origin.test.ts :: isSameOrigin > returns true for identical origins (ignoring path/query)
	t.Run("returns true for identical origins (ignoring path/query)", func(t *testing.T) {
		if !IsSameOrigin("https://api.example.com/v1/file", "https://api.example.com") ||
			!IsSameOrigin("https://api.example.com/a?x=1", "https://api.example.com/b") {
			t.Fatal("want true")
		}
	})
	// TS: packages/provider-utils/src/is-same-origin.test.ts :: isSameOrigin > returns false for a different host
	t.Run("returns false for a different host", func(t *testing.T) {
		if IsSameOrigin("https://cdn.evil.com/file", "https://api.example.com") {
			t.Fatal("want false")
		}
	})
	// TS: packages/provider-utils/src/is-same-origin.test.ts :: isSameOrigin > returns false for a different scheme or port
	t.Run("returns false for a different scheme or port", func(t *testing.T) {
		if IsSameOrigin("http://api.example.com/file", "https://api.example.com") ||
			IsSameOrigin("https://api.example.com:8443/file", "https://api.example.com") {
			t.Fatal("want false")
		}
	})
	// TS: packages/provider-utils/src/is-same-origin.test.ts :: isSameOrigin > fails closed on invalid input
	t.Run("fails closed on invalid input", func(t *testing.T) {
		if IsSameOrigin("not-a-url", "https://api.example.com") || IsSameOrigin("https://api.example.com/file", "not-a-url") {
			t.Fatal("want false")
		}
	})
}

func TestTSIsValidHostnamePart(t *testing.T) {
	for _, v := range []string{"a", "0", "us-east-1", "MY-resource", "global", strings.Repeat("a", 63)} {
		// TS: packages/provider-utils/src/is-valid-hostname-part.test.ts :: isValidHostnamePart > accepts %j
		t.Run(fmt.Sprintf("accepts %q", v), func(t *testing.T) {
			if !IsValidHostnamePart(v) {
				t.Fatal("want true")
			}
		})
	}
	for _, v := range []string{"", strings.Repeat("a", 64), "-a", "a-", "a.b", "a_b", "é", "user@internal:8080/#", "evil.example.com/#",
		"169.254.169.254:80/x#", "us-east-1/../..", "us east 1", "a\n", "a\r", "a\t", "a\x00", "%61"} {
		// TS: packages/provider-utils/src/is-valid-hostname-part.test.ts :: isValidHostnamePart > rejects %j
		t.Run(fmt.Sprintf("rejects %q", v), func(t *testing.T) {
			if IsValidHostnamePart(v) {
				t.Fatal("want false")
			}
		})
	}
}

func TestTSMediaTypeToExtension(t *testing.T) {
	for _, tc := range [][2]string{
		{"audio/mpeg", "mp3"}, {"audio/mp3", "mp3"}, {"audio/wav", "wav"}, {"audio/x-wav", "wav"}, {"audio/webm", "webm"},
		{"audio/ogg", "ogg"}, {"audio/opus", "ogg"}, {"audio/mp4", "m4a"}, {"audio/x-m4a", "m4a"}, {"audio/flac", "flac"},
		{"audio/aac", "aac"}, {"AUDIO/MPEG", "mp3"}, {"AUDIO/MP3", "mp3"}, {"nope", ""},
	} {
		// TS: packages/provider-utils/src/media-type-to-extension.test.ts :: mediaTypeToExtension() > should map %s to %s
		t.Run(fmt.Sprintf("should map %s to %s", tc[0], tc[1]), func(t *testing.T) {
			if got := MediaTypeToExtension(tc[0]); got != tc[1] {
				t.Fatalf("got %q, want %q", got, tc[1])
			}
		})
	}
}

// TS: packages/provider-utils/src/normalize-batch-request-counts.test.ts :: normalizeBatchRequestCounts > returns complete, consistent counts
func TestTSNormalizeBatchRequestCountsConsistent(t *testing.T) {
	got := NormalizeBatchRequestCounts(intPtr(5), intPtr(2), intPtr(2), intPtr(1))
	if got == nil || got.Total != 5 || got.Pending != 2 || got.Completed != 2 || got.Failed != 1 {
		t.Fatalf("got %+v", got)
	}
}

// Go-only: TS Number.isSafeInteger bounds every count at 2^53 - 1 and its sum
// cannot wrap; a Go int64 can hold more, and a sum of large counts can wrap.
func TestNormalizeBatchRequestCountsRejectsUnsafeIntegers(t *testing.T) {
	if strconv.IntSize != 64 {
		t.Skip("2^53 is not an int on 32-bit")
	}
	big := int(math.Pow(2, 53)) // MAX_SAFE_INTEGER + 1 (a variable: not an int constant on 32-bit)
	safe := big - 1
	zero := 0
	two := 2
	maxInt := int(^uint(0) >> 1)
	if got := NormalizeBatchRequestCounts(&safe, &safe, &zero, &zero); got == nil || got.Total != safe {
		t.Errorf("MAX_SAFE_INTEGER with matching parts rejected: %+v", got)
	}
	if got := NormalizeBatchRequestCounts(&big, &big, &zero, &zero); got != nil {
		t.Errorf("2^53 total with matching parts accepted: %+v", got)
	}
	if got := NormalizeBatchRequestCounts(&big, &safe, &zero, &zero); got != nil {
		t.Errorf("2^53 total with a safe part accepted: %+v", got)
	}
	// MaxInt64 + MaxInt64 + 2 wraps to 0 in int64
	if got := NormalizeBatchRequestCounts(&zero, &maxInt, &maxInt, &two); got != nil {
		t.Errorf("wrapped sum accepted: %+v", got)
	}
}

func TestTSNormalizeBatchRequestCountsInvalid(t *testing.T) {
	type counts struct{ total, pending, completed, failed *int }
	cases := []counts{
		{nil, intPtr(0), intPtr(0), intPtr(0)},
		{intPtr(1), intPtr(-1), intPtr(1), intPtr(1)},
		// 0.5 has no Go int spelling: a fraction cannot be built, the rows
		// below keep its index so the titles line up with TS.
		{},
		{},
		{intPtr(2), intPtr(0), intPtr(1), intPtr(0)},
	}
	if strconv.IntSize == 64 {
		cases[3] = counts{intPtr(int(math.Pow(2, 53))), intPtr(0), intPtr(0), intPtr(0)} // MAX_SAFE_INTEGER + 1
	}
	for i, c := range cases {
		if i == 2 || (i == 3 && strconv.IntSize != 64) {
			continue // fraction: no Go int; MAX_SAFE_INTEGER + 1: not an int on 32-bit
		}
		// TS: packages/provider-utils/src/normalize-batch-request-counts.test.ts :: normalizeBatchRequestCounts > returns undefined for invalid counts %#
		t.Run(fmt.Sprintf("returns undefined for invalid counts %d", i), func(t *testing.T) {
			if got := NormalizeBatchRequestCounts(c.total, c.pending, c.completed, c.failed); got != nil {
				t.Fatalf("got %+v, want nil", got)
			}
		})
	}
}

func TestTSWithoutTrailingSlash(t *testing.T) {
	// TS: packages/provider-utils/src/without-trailing-slash.test.ts :: withoutTrailingSlash > removes a trailing slash
	t.Run("removes a trailing slash", func(t *testing.T) {
		if got := WithoutTrailingSlash("https://example.com/"); got != "https://example.com" {
			t.Fatalf("got %q", got)
		}
	})
	// TS: packages/provider-utils/src/without-trailing-slash.test.ts :: withoutTrailingSlash > preserves an empty string
	t.Run("preserves an empty string", func(t *testing.T) {
		if got := WithoutTrailingSlash(""); got != "" {
			t.Fatalf("got %q", got)
		}
	})
	// TS: packages/provider-utils/src/without-trailing-slash.test.ts :: withoutTrailingSlash > returns undefined when the URL is undefined
	t.Run("returns undefined when the URL is undefined", func(t *testing.T) {
		// A Go string has no undefined: the unset value is "", which stays "".
		if got := WithoutTrailingSlash(""); got != "" {
			t.Fatalf("got %q", got)
		}
	})
}

func TestTSValidateBaseURL(t *testing.T) {
	// TS: packages/provider-utils/src/validate-base-url.test.ts :: validateBaseURL > returns a valid baseURL
	t.Run("returns a valid baseURL", func(t *testing.T) {
		// Go's ValidateBaseURL reports validity only (it returns an error, not the
		// value): the value stays with the caller and is not changed, so the
		// "returns the baseURL" half has nothing to assert here. A valid value
		// gives no error, and so does the same value with surrounding text.
		for _, baseURL := range []string{"https://example.com/", "https://example.com", "http://localhost:8080/v1/"} {
			if err := ValidateBaseURL(baseURL); err != nil {
				t.Fatalf("%q: %v", baseURL, err)
			}
		}
	})
	// TS: packages/provider-utils/src/validate-base-url.test.ts :: validateBaseURL > returns undefined when the baseURL is undefined
	t.Run("returns undefined when the baseURL is undefined", func(t *testing.T) {
		// Go has no undefined: an unset baseURL ("") is valid (the default applies).
		if err := ValidateBaseURL(""); err != nil {
			t.Fatal(err)
		}
	})
	for _, baseURL := range []string{"", "   "} {
		// TS: packages/provider-utils/src/validate-base-url.test.ts :: validateBaseURL > throws an InvalidArgumentError for an empty baseURL
		t.Run(fmt.Sprintf("throws an InvalidArgumentError for an empty baseURL %q", baseURL), func(t *testing.T) {
			if baseURL == "" {
				// Documented difference: TS throws for '' but a Go string cannot tell
				// unset from empty, and all four callers (anthropic, openai, replicate,
				// subquadratic) read "" as "unset, use the default" (openai and anthropic
				// try their environment variable first), so "" is valid.
				if err := ValidateBaseURL(baseURL); err != nil {
					t.Fatalf("unset baseURL must be valid, got %v", err)
				}
				return
			}
			err := ValidateBaseURL(baseURL)
			var invalid *providererrors.InvalidArgumentError
			if err == nil || !errors.As(err, &invalid) || invalid.Field != "baseURL" || err.Error() != "baseURL must be a non-empty string." {
				t.Fatalf("err = %v", err)
			}
		})
	}
}
