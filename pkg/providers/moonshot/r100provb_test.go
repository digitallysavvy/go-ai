package moonshot

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Ports of TS 45ddf7d244 (declare model capabilities per model ID): the
// matrix is hand-ported and checked cell by cell against the TS source file
// when the TS checkout is present.

func r100provbTSSource(t *testing.T, rel string) string {
	t.Helper()
	var candidates []string
	if repo := os.Getenv("GOAI_TS_REPO"); repo != "" {
		candidates = append(candidates, filepath.Join(repo, rel))
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for ; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		candidates = append(candidates, filepath.Join(dir, "ai", rel))
	}
	for _, path := range candidates {
		if raw, err := os.ReadFile(path); err == nil {
			return string(raw)
		}
	}
	t.Skipf("Skipping: TS checkout (ai/%s) not found; set GOAI_TS_REPO", rel)
	return ""
}

var r100provbRowRe = regexp.MustCompile(`(?s)\n  '([^']+)': \{\n(.*?)\n  \},`)

func r100provbParseMatrix(t *testing.T, source string) (ids []string, rows map[string]languageModelRow) {
	t.Helper()
	a := strings.Index(source, "const languageModelDefinitions = {")
	b := strings.Index(source, "} satisfies Record<string, MoonshotAILanguageModelRow>;")
	if a < 0 || b < a {
		t.Fatal("languageModelDefinitions not found")
	}
	rows = map[string]languageModelRow{}
	for _, m := range r100provbRowRe.FindAllStringSubmatch(source[a:b], -1) {
		cell := func(name string) string {
			c := regexp.MustCompile(`(?m)^    ` + name + `: (.*?),$`).FindStringSubmatch(m[2])
			if c == nil {
				t.Fatalf("%s: cell %s missing", m[1], name)
			}
			return strings.Trim(c[1], "'")
		}
		boolean := func(name string) bool { return cell(name) == "true" }
		dyn := capabilityUnknown
		switch cell("dynamicTools") {
		case "true":
			dyn = capabilityYes
		case "false":
			dyn = capabilityNo
		}
		ids = append(ids, m[1])
		rows[m[1]] = languageModelRow{
			documented: boolean("documented"), image: boolean("image"), video: boolean("video"),
			requiredToolChoice: boolean("requiredToolChoice"), sampling: boolean("sampling"),
			reasoning: reasoningControl(cell("reasoning")), dynamicTools: dyn,
		}
	}
	return ids, rows
}

// Every TS matrix row is in the Go matrix with the same cells, and the Go
// matrix has no extra row.
func TestPortprovbMoonshotMatrixMatchesTS(t *testing.T) {
	source := r100provbTSSource(t, filepath.Join("packages", "moonshotai", "src", "moonshotai-model-catalog.ts"))
	ids, want := r100provbParseMatrix(t, source)
	if len(ids) < 14 {
		t.Fatalf("parsed %d TS rows", len(ids))
	}
	var goIDs []string
	for id := range languageModelMatrix {
		goIDs = append(goIDs, id)
	}
	sort.Strings(goIDs)
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	if !reflect.DeepEqual(goIDs, sorted) {
		t.Errorf("Go matrix IDs %v differ from TS %v", goIDs, sorted)
	}
	for _, id := range ids {
		if got := languageModelMatrix[id]; got != want[id] {
			t.Errorf("%s: got %+v want %+v", id, got, want[id])
		}
	}
	// The fallbacks of the TS source (unlisted moonshot-v1 and unknown rows).
	for _, frag := range []string{
		"documented: false,\n  image: false,\n  video: false,\n  requiredToolChoice: true,\n  sampling: true,\n  reasoning: 'none',\n  dynamicTools: false,",
		"documented: false,\n  image: false,\n  video: false,\n  requiredToolChoice: true,\n  sampling: true,\n  reasoning: 'unknown',\n  dynamicTools: 'unknown',",
	} {
		if !strings.Contains(source, frag) {
			t.Errorf("TS fallback row changed: %q", frag)
		}
	}
}

// Ruling 13: the refactor moved no behavior. The matrix rows agree with the
// catalog for listed and unknown IDs (the family helpers are gone, as in TS).
func TestR100provbMoonshotRowsMatchFamilyPredicates(t *testing.T) {
	ids := []string{"kimi-k2.5", "kimi-k2.6", "kimi-k2.7-code", "kimi-k2.7-code-highspeed", "kimi-k3", "kimi-k3.1-pro", "kimi-k3.1-pro-highspeed",
		"moonshot-v1-8k", "moonshot-v1-auto", "moonshot-v1-new", "moonshot-v1-", "kimi-k4", "kimi-k2.7-code-x", "custom", "", "constructor", "toString", "Moonshot-V1-8k"}
	wantControls := map[string]reasoningControl{
		"kimi-k2.5": reasoningControlThinking, "kimi-k2.6": reasoningControlThinkingWithHistory,
		"kimi-k2.7-code": reasoningControlThinkingAlwaysOn, "kimi-k2.7-code-highspeed": reasoningControlThinkingAlwaysOn,
		"kimi-k3": reasoningControlEffort, "kimi-k3.1-pro": reasoningControlEffort, "kimi-k3.1-pro-highspeed": reasoningControlEffort,
		"moonshot-v1-8k": reasoningControlNone, "moonshot-v1-auto": reasoningControlNone, "moonshot-v1-new": reasoningControlNone, "moonshot-v1-": reasoningControlNone,
	}
	for _, id := range ids {
		row := getLanguageModelRow(id)
		wantControl, listed := wantControls[id]
		if !listed {
			wantControl = reasoningControlUnknown
		}
		if row.reasoning != wantControl {
			t.Errorf("%s: reasoning = %s, want %s", id, row.reasoning, wantControl)
		}
		wantDynamic := capabilityNo
		switch {
		case wantControl == reasoningControlEffort:
			wantDynamic = capabilityYes
		case !listed:
			wantDynamic = capabilityUnknown
		}
		if row.dynamicTools != wantDynamic {
			t.Errorf("%s: dynamicTools = %v, want %v", id, row.dynamicTools, wantDynamic)
		}
		wantRequired := id != "kimi-k2.6" && id != "kimi-k2.7-code" && id != "kimi-k2.7-code-highspeed"
		if row.requiredToolChoice != wantRequired {
			t.Errorf("%s: requiredToolChoice = %v", id, row.requiredToolChoice)
		}
	}
	// An unknown ID is not a Kimi model: sampling options are kept.
	if !getLanguageModelRow("kimi-k4").sampling || getLanguageModelRow("kimi-k4").reasoning != reasoningControlUnknown {
		t.Errorf("unknown kimi-k4 row = %+v", getLanguageModelRow("kimi-k4"))
	}
}
