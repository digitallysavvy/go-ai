package registrylint

// Provider duplicate-helper lint.
//
// Class (recurred across commits 4130e0d82 [hoist duplicated zod-lite helpers],
// 82973c062 [shared IsCrossOriginRedirectHop], e81a7372c / 823996ca9 [shared
// reasoning helpers], plus 31 verbatim copies across 20 providers found on
// catchup-7.0.140: isNilOption x7, getFirstFrameImage/getLastFrameImage x7,
// tokenCount x4, createdTimestamp x3, jsonParseFailure x3, exactkeys.go x3):
//
// Copying the same non-trivial helper across 3 or more provider packages causes
// bug fixes and edge-case improvements to drift (for example, exactkeys.go was
// copied into 3 providers without pkg/internal/jsonexact's pointer-cycle bound).
// This lint hashes the AST-printed body of every non-trivial unexported function
// (>= 150 bytes, excluding serialization.go registration boilerplate) under
// pkg/providers/* and fails whenever the same body appears in 3 or more distinct
// provider packages, unless explicitly tracked in provider_dups.tsv.

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const (
	providerDupMinBodyBytes = 150
	providerDupMinPackages  = 3
)

type providerDupLoc struct {
	pkg  string
	file string
	fn   string
}

type providerDupGroup struct {
	hash string
	pkgs int
	locs []providerDupLoc
}

func scanProviderDupHelpers(t *testing.T, root string) []providerDupGroup {
	t.Helper()
	fset := token.NewFileSet()
	byHash := map[string][]providerDupLoc{}

	_ = filepath.WalkDir(filepath.Join(root, "pkg", "providers"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "third_party" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		if filepath.Base(p) == "serialization.go" {
			return nil
		}
		f, perr := parser.ParseFile(fset, p, nil, 0)
		if perr != nil {
			t.Errorf("%s: %v", p, perr)
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		collectProviderHelpers(fset, rel, f, byHash)
		return nil
	})

	return groupProviderDups(byHash)
}

func collectProviderHelpers(fset *token.FileSet, rel string, f *ast.File, byHash map[string][]providerDupLoc) {
	pkgDir := filepath.ToSlash(filepath.Dir(rel))
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil || fd.Recv != nil || fd.Name.IsExported() || fd.Name.Name == "init" {
			continue
		}
		var buf strings.Builder
		if err := printer.Fprint(&buf, fset, fd.Body); err != nil {
			continue
		}
		body := buf.String()
		if len(body) < providerDupMinBodyBytes {
			continue
		}
		sum := sha256.Sum256([]byte(body))
		hash := hex.EncodeToString(sum[:8])
		byHash[hash] = append(byHash[hash], providerDupLoc{
			pkg:  pkgDir,
			file: rel,
			fn:   fd.Name.Name,
		})
	}
}

func groupProviderDups(byHash map[string][]providerDupLoc) []providerDupGroup {
	var groups []providerDupGroup
	for hash, locs := range byHash {
		pkgs := map[string]bool{}
		for _, l := range locs {
			pkgs[l.pkg] = true
		}
		if len(pkgs) < providerDupMinPackages {
			continue
		}
		sort.Slice(locs, func(i, j int) bool {
			if locs[i].file != locs[j].file {
				return locs[i].file < locs[j].file
			}
			return locs[i].fn < locs[j].fn
		})
		groups = append(groups, providerDupGroup{hash: hash, pkgs: len(pkgs), locs: locs})
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].hash < groups[j].hash })
	return groups
}

func loadProviderDupsTable(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close() //nolint:errcheck
	rows := map[string]string{}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 || strings.TrimSpace(parts[1]) == "" {
			t.Fatalf("%s:%d: expected 2 tab-separated columns (hash, reason)", path, n)
		}
		if _, dup := rows[parts[0]]; dup {
			t.Fatalf("%s:%d: duplicate hash %q", path, n, parts[0])
		}
		rows[parts[0]] = parts[1]
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan %s: %v", path, err)
	}
	return rows
}

func TestProviderDuplicateHelpersLint(t *testing.T) {
	root := rlRepo(t).root
	groups := scanProviderDupHelpers(t, root)
	tablePath := filepath.Join(root, "pkg", "internal", "registrylint", "provider_dups.tsv")
	allow := loadProviderDupsTable(t, tablePath)

	seen := map[string]bool{}
	for _, g := range groups {
		seen[g.hash] = true
		if _, ok := allow[g.hash]; ok {
			continue
		}
		var names []string
		for _, l := range g.locs {
			names = append(names, l.file+":"+l.fn)
		}
		t.Errorf("duplicated helper body [%s] copied across %d provider packages (%s); hoist the shared logic into pkg/providerutils or pkg/internal/... instead of copying it between providers",
			g.hash, g.pkgs, strings.Join(names, ", "))
	}
	var stale []string
	for h := range allow {
		if !seen[h] {
			stale = append(stale, h)
		}
	}
	sort.Strings(stale)
	for _, h := range stale {
		t.Errorf("provider_dups.tsv: stale hash %q (duplicate cluster no longer exists)", h)
	}
}

// TestProviderDuplicateHelpersLintCatchesHistoricalBugs replays the verbatim
// copy-pasted isNilOption helper that existed across 7 providers on
// catchup-7.0.140 and verifies the lint fails before hoisting and passes once
// hoisted to providerutils.IsNilOption.
func TestProviderDuplicateHelpersLintCatchesHistoricalBugs(t *testing.T) {
	const dupBody = `package %s
import "reflect"
func isNilOption(v interface{}) bool {
	if v == nil {
		return true
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface:
		return rv.IsNil()
	}
	return false
}
`
	const hoistedBody = `package %s
import "github.com/digitallysavvy/go-ai/pkg/providerutils"
func checkOpt(v interface{}) bool {
	return providerutils.IsNilOption(v)
}
`
	providers := []string{"google", "googlevertex", "topaz"}
	fset := token.NewFileSet()

	buggyHashes := map[string][]providerDupLoc{}
	for _, p := range providers {
		rel := "pkg/providers/" + p + "/nil_option.go"
		f, err := parser.ParseFile(fset, rel, strings.Replace(dupBody, "%s", p, 1), 0)
		if err != nil {
			t.Fatalf("parse buggy %s: %v", p, err)
		}
		collectProviderHelpers(fset, rel, f, buggyHashes)
	}
	if groups := groupProviderDups(buggyHashes); len(groups) != 1 || groups[0].pkgs != 3 {
		t.Fatalf("buggy groups = %+v, want 1 group across 3 packages", groups)
	}

	fixedHashes := map[string][]providerDupLoc{}
	for _, p := range providers {
		rel := "pkg/providers/" + p + "/nil_option.go"
		f, err := parser.ParseFile(fset, rel, strings.Replace(hoistedBody, "%s", p, 1), 0)
		if err != nil {
			t.Fatalf("parse fixed %s: %v", p, err)
		}
		collectProviderHelpers(fset, rel, f, fixedHashes)
	}
	if groups := groupProviderDups(fixedHashes); len(groups) != 0 {
		t.Fatalf("fixed groups = %+v, want 0", groups)
	}
}
