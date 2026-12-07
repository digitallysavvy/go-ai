package mcp

import "testing"

func tsResourceHref(t *testing.T, raw string) string {
	t.Helper()
	u, err := resourceURLFromServerURL(raw)
	if err != nil {
		t.Fatal(err)
	}
	return oauthURLHref(u)
}

// TS: packages/mcp/src/util/oauth.util.test.ts :: auth-utils > resourceUrlFromServerUrl > should remove fragments
func TestTSOAuthUtilResourceURLRemovesFragments(t *testing.T) {
	for in, want := range map[string]string{
		"https://example.com/path#fragment":         "https://example.com/path",
		"https://example.com#fragment":              "https://example.com/",
		"https://example.com/path?query=1#fragment": "https://example.com/path?query=1",
	} {
		if got := tsResourceHref(t, in); got != want {
			t.Fatalf("%s -> %s, want %s", in, got, want)
		}
	}
}

// TS: packages/mcp/src/util/oauth.util.test.ts :: auth-utils > resourceUrlFromServerUrl > should return URL unchanged if no fragment
func TestTSOAuthUtilResourceURLUnchangedWithoutFragment(t *testing.T) {
	for in, want := range map[string]string{
		"https://example.com":              "https://example.com/",
		"https://example.com/path":         "https://example.com/path",
		"https://example.com/path?query=1": "https://example.com/path?query=1",
	} {
		if got := tsResourceHref(t, in); got != want {
			t.Fatalf("%s -> %s, want %s", in, got, want)
		}
	}
}

// TS: packages/mcp/src/util/oauth.util.test.ts :: auth-utils > resourceUrlFromServerUrl > should keep everything else unchanged
func TestTSOAuthUtilResourceURLKeepsEverythingElse(t *testing.T) {
	for in, want := range map[string]string{
		"https://EXAMPLE.COM/PATH":            "https://example.com/PATH",
		"https://example.com:443/path":        "https://example.com/path",
		"https://example.com:8080/path":       "https://example.com:8080/path",
		"https://example.com?foo=bar&baz=qux": "https://example.com/?foo=bar&baz=qux",
		"https://example.com/":                "https://example.com/",
		"https://example.com/path/":           "https://example.com/path/",
	} {
		if got := tsResourceHref(t, in); got != want {
			t.Fatalf("%s -> %s, want %s", in, got, want)
		}
	}
}

func tsAllowed(t *testing.T, requested, configured string) bool {
	t.Helper()
	got, err := checkOAuthResourceAllowed(requested, configured)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// TS: packages/mcp/src/util/oauth.util.test.ts :: auth-utils > resourceMatches > should match identical URLs
func TestTSOAuthUtilResourceMatchesIdenticalURLs(t *testing.T) {
	if !tsAllowed(t, "https://example.com/path", "https://example.com/path") || !tsAllowed(t, "https://example.com/", "https://example.com/") {
		t.Fatal("identical URLs did not match")
	}
}

// TS: packages/mcp/src/util/oauth.util.test.ts :: auth-utils > resourceMatches > should not match URLs with different paths
func TestTSOAuthUtilResourceDoesNotMatchDifferentPaths(t *testing.T) {
	if tsAllowed(t, "https://example.com/path1", "https://example.com/path2") || tsAllowed(t, "https://example.com/", "https://example.com/path") {
		t.Fatal("different paths matched")
	}
}

// TS: packages/mcp/src/util/oauth.util.test.ts :: auth-utils > resourceMatches > should not match URLs with different domains
func TestTSOAuthUtilResourceDoesNotMatchDifferentDomains(t *testing.T) {
	if tsAllowed(t, "https://example.com/path", "https://example.org/path") {
		t.Fatal("different domains matched")
	}
}

// TS: packages/mcp/src/util/oauth.util.test.ts :: auth-utils > resourceMatches > should not match URLs with different ports
func TestTSOAuthUtilResourceDoesNotMatchDifferentPorts(t *testing.T) {
	if tsAllowed(t, "https://example.com:8080/path", "https://example.com/path") {
		t.Fatal("different ports matched")
	}
}

// TS: packages/mcp/src/util/oauth.util.test.ts :: auth-utils > resourceMatches > should not match URLs where one path is a sub-path of another
func TestTSOAuthUtilResourceSubPaths(t *testing.T) {
	if tsAllowed(t, "https://example.com/mcpxxxx", "https://example.com/mcp") {
		t.Fatal("/mcpxxxx matched /mcp")
	}
	if tsAllowed(t, "https://example.com/folder", "https://example.com/folder/subfolder") {
		t.Fatal("/folder matched /folder/subfolder")
	}
	if !tsAllowed(t, "https://example.com/api/v1", "https://example.com/api") {
		t.Fatal("/api/v1 did not match /api")
	}
}

// TS: packages/mcp/src/util/oauth.util.test.ts :: auth-utils > resourceMatches > should handle trailing slashes vs no trailing slashes
func TestTSOAuthUtilResourceTrailingSlashes(t *testing.T) {
	if !tsAllowed(t, "https://example.com/mcp/", "https://example.com/mcp") {
		t.Fatal("/mcp/ did not match /mcp")
	}
	if tsAllowed(t, "https://example.com/folder", "https://example.com/folder/") {
		t.Fatal("/folder matched /folder/")
	}
}
