package registrylint

import (
	"net/url"
	"testing"
)

// TestR118infraURLParseLowercasesScheme pins the reason of four failopen.tsv
// exactcase rows: a raw comparison of url.Parse(...).Scheme with a lowercase
// literal is safe because net/url lowercases the scheme.
func TestR118infraURLParseLowercasesScheme(t *testing.T) {
	for _, in := range []string{"HTTPS://a/b", "Http://a/b", "hTtPs://a", "HTTP://a"} {
		u, err := url.Parse(in)
		if err != nil {
			t.Fatal(err)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			t.Fatalf("%q: scheme %q not lowercased", in, u.Scheme)
		}
		base, _ := url.Parse("https://a/")
		n, err := base.Parse(in)
		if err != nil || (n.Scheme != "http" && n.Scheme != "https") {
			t.Fatalf("%q resolved: %v %q", in, err, n.Scheme)
		}
	}
}
