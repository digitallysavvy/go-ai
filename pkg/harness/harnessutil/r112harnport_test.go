package harnessutil

import "testing"

// TS 8728f4d47d class: header values supplied by the caller are data. The
// helpers that carry them into request transformations and the normalized
// header set must not interpret "!cmd", $VAR or ${VAR}.
func TestR112harnportHeaderValuesAreLiteral(t *testing.T) {
	t.Setenv("HARNESS_R112_SECRET", "expanded-secret")
	for _, v := range []string{
		"!printf command-ran", "$HARNESS_R112_SECRET", "tenant-${HARNESS_R112_SECRET}", "$!literal-$$HARNESS_R112_SECRET",
		"$(printf command-ran)", "`printf command-ran`", "{env:HARNESS_R112_SECRET}", "{file:/etc/passwd}",
	} {
		normalized, err := NormalizeHeaders(map[string]string{"X-Tenant": v})
		if err != nil || normalized["x-tenant"] != v {
			t.Errorf("NormalizeHeaders %q = %v, %v", v, normalized, err)
		}
		tr, err := CreateCredentialRequestTransformation(CreateCredentialRequestTransformationOptions{
			MatchURL:         "https://api.example.com/v1",
			MatchHeaders:     map[string]string{"x-api-key": v},
			TransformHeaders: map[string]string{"x-api-key": v},
		})
		if err != nil {
			t.Fatal(err)
		}
		if tr.Transform.Headers["x-api-key"] != v || tr.Match.Headers[0].Value.Exact != v {
			t.Errorf("transformation for %q = %+v", v, tr)
		}
	}
}

// ShellQuote is the only place a value reaches a shell: every value must
// round-trip through one pair of single quotes (the quote itself is closed,
// escaped and reopened), so "$VAR", "!cmd", backticks and "$(...)" stay inert.
func TestR112harnportShellQuoteKeepsValuesInert(t *testing.T) {
	cases := map[string]string{
		"$HOME":           `'$HOME'`,
		"${HOME}":         `'${HOME}'`,
		"!printf x":       `'!printf x'`,
		"$(id)":           `'$(id)'`,
		"`id`":            "'`id`'",
		"it's":            `'it'\''s'`,
		"a'; rm -rf /; '": `'a'\''; rm -rf /; '\'''`,
		"":                `''`,
		"line1\nline2":    "'line1\nline2'",
		`back\slash$`:     `'back\slash$'`,
	}
	for in, want := range cases {
		if got := ShellQuote(in); got != want {
			t.Errorf("ShellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}
