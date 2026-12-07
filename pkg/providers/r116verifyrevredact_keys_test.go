package providers_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// r116vKeyExceptions are reads of providerOptions[key] that are not a provider
// options key the encodability / cycle checks must cover, with the reason.
var r116vKeyExceptions = map[string]string{
	"bedrock:anthropic":       "bedrock's anthropic block is validated by validateBedrockAnthropicOptions",
	"google:generationConfig": "a member of a request body, not a providerOptions key",
	"xai:tools":               "realtime config.ProviderOptions member, not a provider key",
}

var r116vCheckCallee = regexp.MustCompile(`(?i)^(CheckProviderOptionsEncodable|CheckOptionCycle|checkOptionsEncodable)$`)

// The keys a package's option checks look at equal the keys its readers read:
// for every package that calls an encodability / cycle check, each literal key
// read as providerOptions["key"] is passed to every check function the package
// uses (a call whose key is not a literal, such as a loop over the spellings,
// covers every key), so a reader on one spelling cannot be left unguarded
// because the check was written for another (fishAudio vs fishaudio).
func TestR116verifyrevredactCheckedKeysEqualReadKeys(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	lit := func(e ast.Expr) (string, bool) {
		if b, ok := e.(*ast.BasicLit); ok && b.Kind == token.STRING {
			s, err := strconv.Unquote(b.Value)
			return s, err == nil
		}
		return "", false
	}
	var name func(e ast.Expr) string
	name = func(e ast.Expr) string {
		switch x := e.(type) {
		case *ast.Ident:
			return x.Name
		case *ast.SelectorExpr:
			return name(x.X) + "." + x.Sel.Name
		}
		return ""
	}
	checked := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		reads := map[string]bool{}
		perCallee := map[string]map[string]bool{}
		wildcard := map[string]bool{}
		fset := token.NewFileSet()
		_ = filepath.Walk(e.Name(), func(p string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			if filepath.Dir(p) != e.Name() { // sub-packages are their own provider
				return nil
			}
			f, err := parser.ParseFile(fset, p, nil, 0)
			if err != nil {
				return nil
			}
			ast.Inspect(f, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.IndexExpr:
					if strings.HasSuffix(strings.ToLower(name(x.X)), "provideroptions") {
						if k, ok := lit(x.Index); ok {
							reads[k] = true
						}
					}
				case *ast.CallExpr:
					fn := name(x.Fun)
					if i := strings.LastIndex(fn, "."); i >= 0 {
						fn = fn[i+1:]
					}
					if !r116vCheckCallee.MatchString(fn) {
						return true
					}
					if perCallee[fn] == nil {
						perCallee[fn] = map[string]bool{}
					}
					lits := 0
					for _, a := range x.Args {
						if k, ok := lit(a); ok {
							perCallee[fn][k] = true
							lits++
						}
					}
					if lits == 0 {
						wildcard[fn] = true
					}
				}
				return true
			})
			return nil
		})
		if len(perCallee) == 0 {
			continue
		}
		checked++
		for fn, keys := range perCallee {
			if wildcard[fn] {
				continue
			}
			var missing []string
			for k := range reads {
				if keys[k] {
					continue
				}
				if _, ok := r116vKeyExceptions[e.Name()+":"+k]; ok {
					continue
				}
				missing = append(missing, k)
			}
			sort.Strings(missing)
			if len(missing) > 0 {
				t.Errorf("%s: %s covers %v but the readers also read %v", e.Name(), fn, r116vSortedKeys(keys), missing)
			}
		}
	}
	if checked < 20 {
		t.Errorf("only %d packages with option checks found", checked)
	}
}

func r116vSortedKeys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
