package registrylint

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// rlProviderCountDocs are the pages that state the number of providers.
var rlProviderCountDocs = []string{
	"README.md",
	"docs/README.md",
	"docs/00-introduction/index.mdx",
	"docs/01-announcing-go-ai/index.mdx",
	"docs/02-foundations/02-providers-and-models.mdx",
	"docs/02-getting-started/01-navigating-the-library.mdx",
	"docs/05-providers/index.mdx",
	"docs/05-providers/01-overview.mdx",
}

var (
	rlProviderCountRe = regexp.MustCompile(`\b(\d+) (?:AI |model |supported )?providers?\b`)
	rlSitePkgRe       = regexp.MustCompile(`\{\s*pkg:\s*'([a-z0-9]+)'`)
)

// TestRegistryProviderCount keeps the published provider count in step with
// providers.tsv: every row without a count=no:<reason> note is a provider
// (it must export a New or Create* constructor), the website list
// (website/src/components/landing/providers.ts, whose length is the site's
// PROVIDER_COUNT) holds exactly those packages, and every "<N> providers"
// figure on the pages in rlProviderCountDocs is N.
func TestRegistryProviderCount(t *testing.T) {
	mod := rlRepo(t)
	ctor := map[string]bool{}
	for _, f := range mod.funcs {
		dir, name, ok := strings.Cut(f.key, ".")
		if !ok || strings.Contains(name, ".") {
			continue
		}
		if name == "New" || (strings.HasPrefix(name, "Create") && len(name) > 6 && name[6] >= 'A' && name[6] <= 'Z') {
			ctor[dir] = true
		}
	}
	counted := map[string]bool{}
	for _, r := range rlReadTSV(t, "providers.tsv") {
		key := r.cols[0]
		note := ""
		if len(r.cols) > 3 {
			note = r.cols[3]
		}
		pkg := strings.TrimPrefix(key, "pkg/providers/")
		if i := strings.Index(note, "count=no:"); i >= 0 {
			if strings.TrimSpace(note[i+len("count=no:"):]) == "" {
				t.Errorf("providers.tsv:%d: count=no needs a reason", r.line)
			}
			continue
		}
		if !ctor[key] {
			t.Errorf("providers.tsv:%d: %s counts as a provider but exports no New or Create* constructor; add count=no:<reason> to its note if it is not a provider", r.line, key)
		}
		counted[pkg] = true
	}
	n := len(counted)
	if n < 10 {
		t.Fatalf("only %d providers counted; the table read is broken", n)
	}

	src, err := os.ReadFile(filepath.Join(mod.root, "website/src/components/landing/providers.ts"))
	if err != nil {
		t.Fatalf("read providers.ts: %v", err)
	}
	site := map[string]bool{}
	for _, m := range rlSitePkgRe.FindAllStringSubmatch(string(src), -1) {
		if site[m[1]] {
			t.Errorf("providers.ts lists %q twice", m[1])
		}
		site[m[1]] = true
	}
	var missing, extra []string
	for p := range counted {
		if !site[p] {
			missing = append(missing, p)
		}
	}
	for p := range site {
		if !counted[p] {
			extra = append(extra, p)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 {
		t.Errorf("website/src/components/landing/providers.ts misses providers from providers.tsv: %v", missing)
	}
	if len(extra) > 0 {
		t.Errorf("website/src/components/landing/providers.ts lists packages that are not counted providers in providers.tsv: %v", extra)
	}

	for _, doc := range rlProviderCountDocs {
		b, err := os.ReadFile(filepath.Join(mod.root, doc))
		if err != nil {
			t.Errorf("read %s: %v", doc, err)
			continue
		}
		found := 0
		for i, line := range strings.Split(string(b), "\n") {
			for _, m := range rlProviderCountRe.FindAllStringSubmatch(line, -1) {
				found++
				if got, _ := strconv.Atoi(m[1]); got != n {
					t.Errorf("%s:%d: states %q; providers.tsv counts %d providers", doc, i+1, m[0], n)
				}
			}
		}
		if found == 0 {
			t.Errorf("%s states no provider count; remove it from rlProviderCountDocs or restore the figure", doc)
		}
	}
	t.Logf("providers: %d (providers.tsv rows without count=no), website list %d", n, len(site))
}
