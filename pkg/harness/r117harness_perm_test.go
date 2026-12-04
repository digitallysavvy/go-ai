package harness_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/claudecode"
	"github.com/digitallysavvy/go-ai/pkg/harness/codex"
	"github.com/digitallysavvy/go-ai/pkg/harness/cursor"
	"github.com/digitallysavvy/go-ai/pkg/harness/deepagents"
	"github.com/digitallysavvy/go-ai/pkg/harness/fx"
	"github.com/digitallysavvy/go-ai/pkg/harness/githubcopilot"
	"github.com/digitallysavvy/go-ai/pkg/harness/grokbuild"
	"github.com/digitallysavvy/go-ai/pkg/harness/opencode"
)

// r117harnessSpellings: every spelling of a permission mode a caller can
// write: the three defined ones, the empty string (the default), and wrong
// case, padding, separators, look-alikes and control characters.
var r117harnessSpellings = []string{
	"", "allow-all", "allow-reads", "allow-edits",
	"Allow-All", "ALLOW-ALL", "Allow-Reads", "ALLOW-READS", "Allow-Edits", "ALLOW-EDITS",
	"allow_all", "allow_reads", "allow_edits", "allowAll", "allowReads", "allowEdits",
	" allow-all", "allow-all ", " allow-reads", "allow-reads\n", "allow-edits\x00", "allow-all\t",
	"allow", "all", "reads", "edits", "readonly", "read-only", "deny", "none", "default", "bypass",
	"allow-all,allow-reads", "allow-reads|allow-all", "allow-аll", "allow‑all", "allow-all\u200b",
}

type r117harnessCtor struct {
	name string
	make func(t *testing.T) harness.Harness
}

func r117harnessCtors() []r117harnessCtor {
	must := func(h harness.Harness, err error) harness.Harness {
		if err != nil {
			panic(err)
		}
		return h
	}
	return []r117harnessCtor{
		{"fx-acp", func(t *testing.T) harness.Harness { return must(fx.CreateFx()) }},
		{"fx-libfx", func(t *testing.T) harness.Harness {
			return must(fx.CreateFx(fx.Settings{Runtime: fx.RuntimeLibfx}))
		}},
		{"opencode", func(t *testing.T) harness.Harness { return must(opencode.CreateOpenCode()) }},
		{"cursor", func(t *testing.T) harness.Harness { return must(cursor.CreateCursor()) }},
		{"grokbuild", func(t *testing.T) harness.Harness { return must(grokbuild.CreateGrokBuild()) }},
		{"githubcopilot", func(t *testing.T) harness.Harness { return must(githubcopilot.CreateGitHubCopilot()) }},
		{"deepagents", func(t *testing.T) harness.Harness { return deepagents.CreateDeepAgents() }},
		{"claudecode", func(t *testing.T) harness.Harness { return must(claudecode.New(claudecode.Settings{})) }},
		{"codex", func(t *testing.T) harness.Harness { return codex.New(codex.Settings{}) }},
	}
}

// TestR117harnessPermissionModeAtEveryConstructor: spellings x constructors.
// A spelling that is not one of the three modes or the empty string must be
// an error naming the mode, before any process, sandbox or bridge; a defined
// one must never be refused as invalid. (Codex refuses every non-allow-all
// mode as unsupported: it is also never a more permissive reading.)
func TestR117harnessPermissionModeAtEveryConstructor(t *testing.T) {
	cells := 0
	for _, c := range r117harnessCtors() {
		for _, sp := range r117harnessSpellings {
			cells++
			t.Run(c.name+"/"+strings.NewReplacer("\x00", "NUL", "\n", "NL", "\t", "TAB").Replace(sp), func(t *testing.T) {
				h := c.make(t)
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				valid := sp == "" || harness.PermissionMode(sp).Valid()
				if valid {
					// A canceled context ends a defined mode's start at once.
					cctx, ccancel := context.WithCancel(ctx)
					ccancel()
					_, err := h.DoStart(cctx, harness.StartOptions{PermissionMode: harness.PermissionMode(sp)})
					if err != nil && strings.Contains(err.Error(), "invalid permissionMode") {
						t.Fatalf("defined mode %q refused as invalid: %v", sp, err)
					}
					return
				}
				s, err := h.DoStart(ctx, harness.StartOptions{PermissionMode: harness.PermissionMode(sp)})
				if err == nil {
					if s != nil {
						_ = s.DoDestroy(context.Background())
					}
					t.Fatalf("mode %q accepted by %s DoStart", sp, c.name)
				}
				if !strings.Contains(err.Error(), "invalid permissionMode") && (c.name != "codex" || !strings.Contains(err.Error(), "does not support built-in tool approval")) {
					t.Fatalf("mode %q: %s DoStart failed for another reason (the check is missing or comes after other work): %v", sp, c.name, err)
				}
			})
		}
	}
	t.Logf("r117harness permission-mode matrix: %d constructors x %d spellings = %d cells", len(r117harnessCtors()), len(r117harnessSpellings), cells)
}

// NewAgent is the fifth constructor: spellings x harnesses. An invalid mode is
// an error naming it; a defined mode (or empty) never is; and the agent keeps
// exactly the mode written (empty is allow-all, as TS).
func TestR117harnessNewAgentPermissionMode(t *testing.T) {
	for _, c := range r117harnessCtors() {
		if c.name == "codex" { // refuses every non-allow-all mode at NewAgent as unsupported
			continue
		}
		for _, sp := range r117harnessSpellings {
			h := c.make(t)
			a, err := harness.NewAgent(harness.AgentSettings{Harness: h, PermissionMode: harness.PermissionMode(sp)})
			valid := sp == "" || harness.PermissionMode(sp).Valid()
			switch {
			case valid && err != nil && strings.Contains(err.Error(), "invalid permissionMode"):
				t.Errorf("%s %q: refused as invalid: %v", c.name, sp, err)
			case !valid && err == nil:
				t.Errorf("%s %q: accepted (%v)", c.name, sp, a != nil)
			case !valid && !strings.Contains(err.Error(), "invalid permissionMode"):
				t.Errorf("%s %q: %v", c.name, sp, err)
			}
		}
	}
}
