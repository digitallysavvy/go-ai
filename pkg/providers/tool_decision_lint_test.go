package providers_test

// The lint of the provider-tool decision class: a tool is a provider tool if
// and only if its Type is "provider" (TS tool.type === 'provider'), decided in
// ONE place, providerutils.IsProviderToolType / ProviderToolID. A provider
// file must not decide it itself: no read of a tool's ProviderID, no
// comparison of a tool's Name with an id-shaped literal or an id prefix, no
// switch on a tool's Name, and no comparison of a tool's Type with "provider".
// Constructors may assign ProviderID and Type; everything else asks the
// predicate. A new site that skips the predicate fails here, and the plants
// below prove the scanner sees each spelling.
//
// Limits: this is a line scanner. It cannot see a decision made through a
// helper in another file with other variable names, a comparison on a variable
// that is not named t / tool / tools[i] / built / tl, a method on a named type,
// a table in generated code, or a rule allowed for a whole file (an allowlist
// row covers every line of that file for that rule). The generated tests
// (tool_decision_generated_test.go in each provider package, built from the
// providers' own constructors, and tool_decision_public_test.go over 18 model
// surfaces through the public API: request, history and response) are the real
// check; this lint only catches the obvious spellings early.

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

type toolDecisionRule struct {
	name string
	re   *regexp.Regexp
}

var toolDecisionRules = []toolDecisionRule{
	// a read of ProviderID (an assignment `x.ProviderID = id` is a constructor)
	{"ProviderID read", regexp.MustCompile(`\.ProviderID\b`)},
	// a tool's Name compared with an id-shaped literal ("openai.shell")
	{"Name vs id literal", regexp.MustCompile(`\b(t|tool|tools\[[^\]]*\]|built|tl)\.Name\s*(==|!=)\s*"[A-Za-z0-9_-]+\.`)},
	{"id literal vs Name", regexp.MustCompile(`"[A-Za-z0-9_-]+\.[A-Za-z0-9_.-]*"\s*(==|!=)\s*\b(t|tool|tools\[[^\]]*\]|built|tl)\.Name\b`)},
	// a tool's Name tested against an id prefix
	{"Name prefix", regexp.MustCompile(`HasPrefix\(\s*\b(t|tool|tools\[[^\]]*\]|built|tl)\.Name\s*,`)},
	// a switch on a tool's Name
	{"switch on Name", regexp.MustCompile(`switch\s+(t|tool|tools\[[^\]]*\]|built|tl)\.Name\s*\{`)},
	// a comparison of a tool's Type with "provider"
	{"Type compare", regexp.MustCompile(`\b(t|tool|tools\[[^\]]*\]|built|tl)\.Type\s*(==|!=)\s*((types\.)?ToolTypeProviderDefined|"provider")`)},
	{"Type switch", regexp.MustCompile(`switch\s+(t|tool|tools\[[^\]]*\]|built|tl)\.Type\s*\{`)},
}

// toolDecisionAllowed lists, per file (slash path under pkg/) and rule, the
// call sites that may decide, each with its reason. A line is judged by file
// and rule, so the list stays short; an entry with no reason fails.
var toolDecisionAllowed = map[string]map[string]string{
	"providerutils/tool_name_mapping.go": {
		"ProviderID read": "the predicate's own helper: ProviderToolID",
		"Type compare":    "the predicate itself: IsProviderToolType",
	},
	"providerutils/tool/converter.go": {
		"ProviderID read": "DropProviderDefinedTools, after its own Type check; pkg/providerutils/tool cannot import providerutils (import cycle)",
		"Type compare":    "the same Type check, spelled as the predicate (import cycle)",
	},
	"providers/internal/toolshapes/toolshapes.go": {
		"ProviderID read": "test support: builds the shapes from a constructor's tool and derives the expectation",
	},
	"providerutils/tool/resolve_schemas.go": {
		"Type compare": "isFunctionTool: the predicate negated (import cycle with providerutils)",
	},
}

type toolDecisionHit struct {
	line int
	rule string
	text string
}

// scanToolDecisions returns the lines of src that decide "is a provider tool"
// by hand.
func scanToolDecisions(src string) []toolDecisionHit {
	var hits []toolDecisionHit
	for i, line := range strings.Split(src, "\n") {
		code := line
		if j := strings.Index(code, " // "); j >= 0 {
			code = code[:j]
		}
		if strings.HasPrefix(strings.TrimSpace(code), "//") {
			continue
		}
		for _, r := range toolDecisionRules {
			if !r.re.MatchString(code) {
				continue
			}
			// an assignment `x.ProviderID = id` is a constructor, not a decision
			if r.name == "ProviderID read" {
				loc := r.re.FindStringIndex(code)
				after := strings.TrimLeft(code[loc[0]+len(".ProviderID"):], " \t")
				if strings.HasPrefix(after, "=") && !strings.HasPrefix(after, "==") {
					continue
				}
			}
			hits = append(hits, toolDecisionHit{i + 1, r.name, strings.TrimSpace(line)})
		}
	}
	return hits
}

func TestToolDecisionLintScansProviderFiles(t *testing.T) {
	for file, rules := range toolDecisionAllowed {
		for rule, reason := range rules {
			if strings.TrimSpace(reason) == "" {
				t.Errorf("%s / %s: allowed with no reason", file, rule)
			}
		}
	}
	scanned := 0
	used := map[string]map[string]bool{}
	for _, root := range []string{".", "../providerutils"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			scanned++
			rel := filepath.ToSlash(filepath.Join("providers", path))
			if root != "." {
				rel = filepath.ToSlash(strings.TrimPrefix(filepath.Join(root, strings.TrimPrefix(path, root)), "../"))
			}
			for _, h := range scanToolDecisions(string(b)) {
				if reason, ok := toolDecisionAllowed[rel][h.rule]; ok && reason != "" {
					if used[rel] == nil {
						used[rel] = map[string]bool{}
					}
					used[rel][h.rule] = true
					continue
				}
				t.Errorf("%s:%d: %s decides the provider tool by hand (use providerutils.IsProviderToolType / ProviderToolID): %s", rel, h.line, h.rule, h.text)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if scanned < 200 {
		t.Fatalf("scanned only %d files", scanned)
	}
	for file, rules := range toolDecisionAllowed {
		for rule := range rules {
			if !used[file][rule] {
				t.Errorf("allowlist row %s / %s matches nothing: remove it", file, rule)
			}
		}
	}
}

// Plants: every spelling the scanner must see.
func TestToolDecisionLintPlants(t *testing.T) {
	for _, plant := range []struct{ src, rule string }{
		{`if tool.ProviderID == "openai.shell" {`, "ProviderID read"},
		{`id := t.ProviderID`, "ProviderID read"},
		{`for _, id := range []string{t.ProviderID, t.Name} {`, "ProviderID read"},
		{`x := tools[i].ProviderID`, "ProviderID read"},
		{`if t.Name == "xai.web_search" {`, "Name vs id literal"},
		{`if tool.Name != "openai.web_search" {`, "Name vs id literal"},
		{`if "anthropic.bash_20250124" == t.Name {`, "id literal vs Name"},
		{`if strings.HasPrefix(t.Name, "anthropic.") {`, "Name prefix"},
		{`if strings.HasPrefix(tools[i].Name, "xai.") {`, "Name prefix"},
		{`switch t.Name {`, "switch on Name"},
		{`switch tool.Name {`, "switch on Name"},
		{`if t.Type == types.ToolTypeProviderDefined {`, "Type compare"},
		{`if tool.Type != "provider" {`, "Type compare"},
		{`if tools[i].Type == types.ToolTypeProviderDefined && x {`, "Type compare"},
		{`switch t.Type {`, "Type switch"},
	} {
		hits := scanToolDecisions("package x\n" + plant.src + "\n")
		found := false
		for _, h := range hits {
			found = found || h.rule == plant.rule
		}
		if !found {
			t.Errorf("plant %q: rule %q did not fire (hits %v)", plant.src, plant.rule, hits)
		}
	}
	// what must not fire: a constructor, a comment, a wire field
	for _, ok := range []string{
		`t.ProviderID = id`,
		`t.Type = types.ToolTypeProviderDefined`,
		`ProviderID: "openai.shell",`,
		`// if t.Name == "openai.shell" {`,
		`if part.Name == "tool_use" {`,
		`if providerutils.IsProviderToolType(t) {`,
		`id := providerutils.ProviderToolID(t)`,
	} {
		if hits := scanToolDecisions("package x\n" + ok + "\n"); len(hits) != 0 {
			t.Errorf("clean line %q fired: %v", ok, hits)
		}
	}
}

// Every provider package that asks the predicate has the generated decision
// test (tool_decision_generated_test.go over provider x tool shape); a new
// package that decides without one fails here.
func TestToolDecisionEveryDecidingPackageHasTheGeneratedTest(t *testing.T) {
	covered := map[string]string{
		"openai/responses": "driven through the openai package's generated test (PrepareToolsWithError)",
	}
	deciding := map[string]bool{}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), "IsProviderToolType(") || strings.Contains(string(b), "ProviderToolID(") {
			deciding[filepath.ToSlash(filepath.Dir(path))] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(deciding) < 10 {
		t.Fatalf("only %d deciding packages found", len(deciding))
	}
	for dir := range deciding {
		if _, ok := covered[dir]; ok {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "tool_decision_generated_test.go")); err != nil {
			t.Errorf("%s asks the provider-tool predicate but has no tool_decision_generated_test.go", dir)
		}
	}
}
