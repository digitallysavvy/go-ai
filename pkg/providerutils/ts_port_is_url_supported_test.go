package providerutils_test

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// TS isUrlSupported({ mediaType, url, supportedUrls }) is
// providerutils.MatchesSupportedURL over providerutils.CompileSupportedURLPatterns.
// Go idiom for every case here: a TS RegExp literal is its Go source string
// (an `i` flag is the inline (?i) group); an empty supportedUrls is an empty map.

func tsPortIsURLSupported(mediaType, url string, supported map[string][]string) bool {
	return providerutils.MatchesSupportedURL(providerutils.CompileSupportedURLPatterns(supported), mediaType, url)
}

// TestTSPortIsURLSupportedTable runs each TS case of is-url-supported.test.ts
// that is one call with one boolean result.
func TestTSPortIsURLSupportedTable(t *testing.T) {
	for _, c := range []struct {
		name      string
		mediaType string
		url       string
		supported map[string][]string
		want      bool
	}{
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > when the model does not support any URLs > should return false
		{"should return false", "text/plain", "https://example.com", map[string][]string{}, false},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > when the model supports specific media types and URLs > should return true for exact media type and exact URL match
		{"should return true for exact media type and exact URL match", "text/plain", "https://example.com", map[string][]string{"text/plain": {"https://example\\.com"}}, true},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > when the model supports specific media types and URLs > should return true for exact media type and regex URL match
		{"should return true for exact media type and regex URL match", "image/png", "https://images.example.com/cat.png", map[string][]string{"image/png": {"https://images\\.example\\.com/.+"}}, true},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > when the model supports specific media types and URLs > should return true for exact media type and one of multiple regex URLs match
		{"should return true for exact media type and one of multiple regex URLs match", "image/png", "https://another.com/img.png", map[string][]string{"image/png": {"https://images\\.example\\.com/.+", "https://another\\.com/img\\.png"}}, true},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > when the model supports specific media types and URLs > should return false for exact media type but URL mismatch
		{"should return false for exact media type but URL mismatch", "text/plain", "https://another.com", map[string][]string{"text/plain": {"https://example\\.com"}}, false},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > when the model supports specific media types and URLs > should return false for URL match but media type mismatch
		{"should return false for URL match but media type mismatch", "image/png", "https://example.com", map[string][]string{"text/plain": {"https://example\\.com"}}, false},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > when the model supports URLs via wildcard media type (*) > should return true for wildcard media type and exact URL match
		{"should return true for wildcard media type and exact URL match", "text/plain", "https://example.com", map[string][]string{"*": {"https://example\\.com"}}, true},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > when the model supports URLs via wildcard media type (*) > should return true for wildcard media type and regex URL match
		{"should return true for wildcard media type and regex URL match", "image/jpeg", "https://images.example.com/dog.jpg", map[string][]string{"*": {"https://images\\.example\\.com/.+"}}, true},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > when the model supports URLs via wildcard media type (*) > should return false for wildcard media type but URL mismatch
		{"should return false for wildcard media type but URL mismatch", "video/mp4", "https://another.com", map[string][]string{"*": {"https://example\\.com"}}, false},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > when both specific and wildcard media types are defined > should return true if URL matches under specific media type
		{"should return true if URL matches under specific media type", "text/plain", "https://text.com", map[string][]string{"text/plain": {"https://text\\.com"}, "*": {"https://any\\.com"}}, true},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > when both specific and wildcard media types are defined > should return true if URL matches under wildcard media type even if specific exists
		{"should return true if URL matches under wildcard media type even if specific exists", "text/plain", "https://any.com", map[string][]string{"text/plain": {"https://text\\.com"}, "*": {"https://any\\.com"}}, true},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > when both specific and wildcard media types are defined > should return true if URL matches under wildcard for a non-specified media type
		{"should return true if URL matches under wildcard for a non-specified media type", "image/png", "https://any.com", map[string][]string{"text/plain": {"https://text\\.com"}, "*": {"https://any\\.com"}}, true},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > when both specific and wildcard media types are defined > should return false if URL matches neither specific nor wildcard
		{"should return false if URL matches neither specific nor wildcard", "text/plain", "https://other.com", map[string][]string{"text/plain": {"https://text\\.com"}, "*": {"https://any\\.com"}}, false},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > when both specific and wildcard media types are defined > should return false if URL does not match wildcard for a non-specified media type
		{"should return false if URL does not match wildcard for a non-specified media type", "image/png", "https://other.com", map[string][]string{"text/plain": {"https://text\\.com"}, "*": {"https://any\\.com"}}, false},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > edge cases > should return true if an empty URL matches a pattern
		{"should return true if an empty URL matches a pattern", "text/plain", "", map[string][]string{"text/plain": {".*"}}, true},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > edge cases > should return false if an empty URL does not match a pattern
		{"should return false if an empty URL does not match a pattern", "text/plain", "", map[string][]string{"text/plain": {"https://.+"}}, false},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > case sensitivity > should be case-insensitive for media types
		{"should be case-insensitive for media types", "TEXT/PLAIN", "https://example.com", map[string][]string{"text/plain": {"https://example\\.com"}}, true},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > case sensitivity > should handle case-insensitive regex for URLs if specified
		{"should handle case-insensitive regex for URLs if specified", "text/plain", "https://EXAMPLE.com/path", map[string][]string{"text/plain": {"(?i)https://example\\.com/path"}}, true},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > case sensitivity > should be case-sensitive for URL paths unless the regex specifies otherwise
		{"should be case-sensitive for URL paths unless the regex specifies otherwise", "text/plain", "https://example.com/PATH", map[string][]string{"text/plain": {"https://example\\.com/path"}}, false},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > wildcard subtypes in media types > should return true for wildcard subtype match
		{"should return true for wildcard subtype match", "image/png", "https://example.com", map[string][]string{"image/*": {"https://example\\.com"}}, true},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > wildcard subtypes in media types > should use full wildcard "*" if subtype wildcard is not matched or supported
		{"should use full wildcard \"*\" if subtype wildcard is not matched or supported", "image/png", "https://any.com", map[string][]string{"image/*": {"https://images\\.com"}, "*": {"https://any\\.com"}}, true},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > top-level-only media types > should match a `type/*` key for a top-level-only media type
		{"should match a `type/*` key for a top-level-only media type", "image", "https://example.com/cat.png", map[string][]string{"image/*": {"https://example\\.com/.+"}}, true},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > top-level-only media types > should match the wildcard `*` key for a top-level-only media type
		{"should match the wildcard `*` key for a top-level-only media type", "image", "https://example.com", map[string][]string{"*": {"https://example\\.com"}}, true},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > top-level-only media types > should NOT match a specific `type/subtype` key for a top-level-only media type
		{"should NOT match a specific `type/subtype` key for a top-level-only media type", "image", "https://example.com/cat.png", map[string][]string{"image/png": {"https://example\\.com/.+"}}, false},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > top-level-only media types > should NOT match a different top-level `type/*` key
		{"should NOT match a different top-level `type/*` key", "image", "https://example.com/audio.mp3", map[string][]string{"audio/*": {"https://example\\.com/.+"}}, false},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > empty URL arrays for a media type > should return false if the specific media type has an empty URL array
		{"should return false if the specific media type has an empty URL array", "text/plain", "https://example.com", map[string][]string{"text/plain": {}}, false},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > empty URL arrays for a media type > should fall back to wildcard "*" if specific media type has empty array but wildcard matches
		{"should fall back to wildcard \"*\" if specific media type has empty array but wildcard matches", "text/plain", "https://any.com", map[string][]string{"text/plain": {}, "*": {"https://any\\.com"}}, true},
		// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > empty URL arrays for a media type > should return false if specific media type has empty array and wildcard does not match
		{"should return false if specific media type has empty array and wildcard does not match", "text/plain", "https://another.com", map[string][]string{"text/plain": {}, "*": {"https://any\\.com"}}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := tsPortIsURLSupported(c.mediaType, c.url, c.supported); got != c.want {
				t.Fatalf("supported = %v, want %v", got, c.want)
			}
		})
	}
}

// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > when the model supports specific media types and URLs > should not match image/png against %s
func TestTSPortIsURLSupportedDoesNotMatchImagePNGAgainstOtherTypes(t *testing.T) {
	for _, mediaType := range []string{"image/png-not-supported", "image/png+invalid", "image/png;invalid"} {
		t.Run(mediaType, func(t *testing.T) {
			if tsPortIsURLSupported(mediaType, "gs://example-bucket/image", map[string][]string{"image/png": {"^gs://"}}) {
				t.Fatal("matched, want not supported")
			}
		})
	}
}

// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > stateful regular expressions > returns the same result for repeated global-regexp checks
func TestTSPortIsURLSupportedRepeatedGlobalRegexpChecks(t *testing.T) {
	// Go regexp values carry no lastIndex, and the g and y flags do not exist;
	// the repeated-check results are asserted, the lastIndex == 0 assertion is not.
	supported := map[string][]string{"image/*": {`https://example\.com/asset`}}
	compiled := providerutils.CompileSupportedURLPatterns(supported)
	for i := 0; i < 4; i++ {
		if !providerutils.MatchesSupportedURL(compiled, "image/png", "https://example.com/asset") {
			t.Fatalf("check %d: not supported", i)
		}
	}
}

// TS: packages/provider-utils/src/is-url-supported.test.ts :: isUrlSupported > stateful regular expressions > returns the same result for repeated sticky-regexp checks
func TestTSPortIsURLSupportedRepeatedStickyRegexpChecks(t *testing.T) {
	// Go regexp values carry no lastIndex, and the g and y flags do not exist;
	// the repeated-check results are asserted, the lastIndex == 0 assertion is not.
	supported := map[string][]string{"image/*": {`https://example\.com/asset`}}
	compiled := providerutils.CompileSupportedURLPatterns(supported)
	for i := 0; i < 4; i++ {
		if !providerutils.MatchesSupportedURL(compiled, "image/png", "https://example.com/asset") {
			t.Fatalf("check %d: not supported", i)
		}
	}
}
