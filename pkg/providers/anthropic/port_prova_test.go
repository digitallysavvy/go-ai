package anthropic

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// portprovaCatalogPath locates the TS Anthropic model catalog, or returns "".
// AI_SDK_TS_DIR (the TS repo root, for example a read-only `git archive` export
// of the tracked TS commit), GOAI_TS_CHECKOUT or GOAI_TS_REPO names the TS
// checkout; otherwise the checkout is looked up as an `ai` directory next to
// an ancestor of the test.
func portprovaCatalogPath() string {
	rel := filepath.Join("packages", "anthropic", "src", "anthropic-model-catalog.ts")
	for _, env := range []string{"AI_SDK_TS_DIR", "GOAI_TS_CHECKOUT", "GOAI_TS_REPO"} {
		if root := os.Getenv(env); root != "" {
			return filepath.Join(root, rel)
		}
	}
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for ; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		path := filepath.Join(dir, "ai", rel)
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

// portprovaTrackedTS is the TS commit the Go capability table follows (ai@7.0.187).
// Raise it with the next sync.
const portprovaTrackedTS = "cb13b44329"

// portprovaCheckoutPredatesPin reports whether the catalog file lies in a git
// checkout whose HEAD does not contain portprovaTrackedTS. A file git does not
// track (a `git archive` export) is compared as is.
func portprovaCheckoutPredatesPin(path string) bool {
	dir := filepath.Dir(path)
	if exec.Command("git", "-C", dir, "ls-files", "--error-unmatch", filepath.Base(path)).Run() != nil {
		return false
	}
	err := exec.Command("git", "-C", dir, "merge-base", "--is-ancestor", portprovaTrackedTS, "HEAD").Run()
	var exit *exec.ExitError
	return errors.As(err, &exit)
}

var (
	portprovaRowStart = regexp.MustCompile(`(?m)^  '([^']+)': \{$`)
	portprovaThinking = regexp.MustCompile(`(?s)thinking:\s*(false|\{\s*modes:\s*\[([^\]]*)\],\s*canBeDisabled:\s*(false|'[a-z-]+')\s*,?\s*\})`)
	portprovaEfforts  = regexp.MustCompile(`reasoningEfforts: ([^\n]*)`)
	portprovaField    = func(name string) *regexp.Regexp { return regexp.MustCompile(name + `: ([^,\n]+),`) }
)

// portprovaCatalogRows parses the listed rows of the TS matrix into the
// getModelCapabilities projection, in source order. It skips the test when
// the TS checkout is absent.
func portprovaCatalogRows(t *testing.T) (ids []string, rows map[string]ModelCapabilities) {
	t.Helper()
	path := portprovaCatalogPath()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skip("Skipping: TS checkout not available")
	}
	if portprovaCheckoutPredatesPin(path) {
		t.Skipf("TS checkout predates %s (older catalog): set AI_SDK_TS_DIR to a git archive export of %s", portprovaTrackedTS, portprovaTrackedTS)
	}
	src := string(raw)
	a := strings.Index(src, "const languageModelDefinitions = {")
	b := strings.Index(src, "} satisfies Readonly<Record<string, AnthropicLanguageModelRow>>;")
	if a < 0 || b < a {
		t.Fatal("cannot locate languageModelDefinitions in TS catalog")
	}
	block := src[a:b]
	starts := portprovaRowStart.FindAllStringSubmatchIndex(block, -1)
	if len(starts) < 20 {
		t.Fatalf("parsed only %d rows", len(starts))
	}
	rows = map[string]ModelCapabilities{}
	for i, s := range starts {
		id := block[s[2]:s[3]]
		end := len(block)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		row := block[s[1]:end]
		field := func(name string) string {
			m := portprovaField(name).FindStringSubmatch(row)
			if m == nil {
				t.Fatalf("%s: no %s", id, name)
			}
			return strings.TrimSpace(m[1])
		}
		th := portprovaThinking.FindStringSubmatch(row)
		if th == nil {
			t.Fatalf("%s: cannot parse thinking", id)
		}
		maxOut, _ := strconv.Atoi(field("maxOutputTokens"))
		var modes, canBeDisabled string
		if th[1] != "false" {
			modes, canBeDisabled = th[2], th[3]
		}
		efforts := portprovaEfforts.FindStringSubmatch(row)
		ids = append(ids, id)
		rows[id] = ModelCapabilities{
			MaxOutputTokens:          maxOut,
			SupportsStructuredOutput: field("nativeStructuredOutput") == "true",
			SupportsAdaptiveThinking: strings.Contains(modes, "'adaptive'"),
			// sampling is true, false or onlyWithoutThinking (conditional support is
			// enforced by the thinking-specific request checks): only false rejects.
			RejectsSamplingParameters:              field("sampling") == "false",
			SupportsXHighEffort:                    efforts != nil && strings.Contains(efforts[1], "'xhigh'"),
			RejectsThinkingDisabledAboveHighEffort: canBeDisabled != "'always'",
			RejectsThinkingDisabled:                canBeDisabled == "false" || th[1] == "false",
			RejectsBudgetThinking:                  !strings.Contains(modes, "'budget'"),
			RejectsForcedToolUse:                   field("forcedToolUse") != "true",
			SupportsBetweenToolsThinking:           strings.Contains(modes, "'between-tools'"),
			IsKnownModel:                           field("knownModel") == "true",
		}
	}
	return ids, rows
}

// TestPortprovaCatalogDifferential ports TS ad5f2ad965 (per-model-ID
// capability matrix): every listed TS row must produce the same
// getModelCapabilities projection as the Go GetModelCapabilities. Skipped
// when the TS checkout is absent.
func TestPortprovaCatalogDifferential(t *testing.T) {
	ids, rows := portprovaCatalogRows(t)
	for _, id := range ids {
		if got := GetModelCapabilities(id); got != rows[id] {
			t.Errorf("%s: GetModelCapabilities = %#v, want %#v", id, got, rows[id])
		}
	}
}

// TestPortprovaFableThinkingDisabledAboveHighEffort pins the three models whose
// snapshot flipped to rejectsThinkingDisabledAboveHighEffort=true in TS
// ad5f2ad965 (claude-fable-5, 5-1, 5-2); independent of the TS checkout.
func TestPortprovaFableThinkingDisabledAboveHighEffort(t *testing.T) {
	for _, id := range []string{"claude-fable-5", "claude-fable-5-1", "claude-fable-5-2"} {
		if !GetModelCapabilities(id).RejectsThinkingDisabledAboveHighEffort {
			t.Errorf("%s: RejectsThinkingDisabledAboveHighEffort = false, want true", id)
		}
	}
}

// TestPortprovaUnknownModelCapabilities is the ruling-13 check for the
// catalog refactor: an unknown ID keeps the conservative legacy row for
// non-Claude IDs and the unknown-Claude row for unlisted Claude IDs.
func TestPortprovaUnknownModelCapabilities(t *testing.T) {
	legacy := GetModelCapabilities("llama-3-70b")
	if legacy != (ModelCapabilities{MaxOutputTokens: 4096}) {
		t.Errorf("non-Claude = %#v", legacy)
	}
	c := GetModelCapabilities("claude-future-9")
	if c.IsKnownModel || c.MaxOutputTokens != 128000 || !c.RejectsThinkingDisabledAboveHighEffort || c.RejectsThinkingDisabled || c.RejectsBudgetThinking {
		t.Errorf("unlisted Claude = %#v", c)
	}
}
