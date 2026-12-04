package harness_test

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/acp"
	"github.com/digitallysavvy/go-ai/pkg/harness/claudecode"
	"github.com/digitallysavvy/go-ai/pkg/harness/codex"
	"github.com/digitallysavvy/go-ai/pkg/harness/cursor"
	"github.com/digitallysavvy/go-ai/pkg/harness/deepagents"
	"github.com/digitallysavvy/go-ai/pkg/harness/fx"
	"github.com/digitallysavvy/go-ai/pkg/harness/githubcopilot"
	"github.com/digitallysavvy/go-ai/pkg/harness/grokbuild"
	"github.com/digitallysavvy/go-ai/pkg/harness/opencode"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// r117crharnessNoSandbox is a sandbox that must never be used: every method
// on the nil embedded interface panics.
type r117crharnessNoSandbox struct{ providerutils.SandboxSession }

func (r117crharnessNoSandbox) Description() string { return "r117 no sandbox" }

// Every adapter takes a MintBridgeToken setting (deprecated, ignored: the
// bridge authenticates with an adapter-generated key pair). A caller callback
// of any behaviour (returns a value or empty, panics with an error / a string
// / nil, Goexit, blocks until its context is cancelled) must therefore never
// be invoked by creating the harness or starting a session, must not leave a
// goroutine behind, and a start must never reach a bridge without the key pair.
func TestR117crharnessMintBridgeTokenCellsEveryAdapter(t *testing.T) {
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	type variant struct {
		name string
		fn   func(calls *atomic.Int32) harness.MintBridgeTokenCallback
	}
	variants := []variant{
		{"returns-token", func(c *atomic.Int32) harness.MintBridgeTokenCallback {
			return func(string) string { c.Add(1); return "tok" }
		}},
		{"returns-empty", func(c *atomic.Int32) harness.MintBridgeTokenCallback {
			return func(string) string { c.Add(1); return "" }
		}},
		{"panics-error", func(c *atomic.Int32) harness.MintBridgeTokenCallback {
			return func(string) string { c.Add(1); panic(fmt.Errorf("mint failed")) }
		}},
		{"panics-string", func(c *atomic.Int32) harness.MintBridgeTokenCallback {
			return func(string) string { c.Add(1); panic("mint failed") }
		}},
		{"panics-nil", func(c *atomic.Int32) harness.MintBridgeTokenCallback {
			return func(string) string { c.Add(1); panic(nil) }
		}},
		{"goexit", func(c *atomic.Int32) harness.MintBridgeTokenCallback {
			return func(string) string { c.Add(1); runtime.Goexit(); return "" }
		}},
		{"blocks", func(c *atomic.Int32) harness.MintBridgeTokenCallback {
			return func(string) string { c.Add(1); <-block; return "" }
		}},
	}
	type adapter struct {
		name  string
		build func(m harness.MintBridgeTokenCallback) (harness.Harness, error)
	}
	adapters := []adapter{
		{"acp", func(m harness.MintBridgeTokenCallback) (harness.Harness, error) {
			return acp.CreateACP(acp.Settings{
				HarnessID: "r117mint", MintBridgeToken: m, Executable: "r117-agent", //nolint:staticcheck // the deprecated setting is the subject
				Source:              acp.Source{Type: acp.SourceNPMLocked, PackageJSON: "{\"name\":\"r117\"}\n", PnpmLockYAML: "lockfileVersion: '9.0'\n"},
				ModelMapping:        acp.ModelMapping{Type: acp.ModelMappingSessionModel, Path: "model"},
				IsMcpToolCall:       func(acp.ToolCall) bool { return false },
				ResolveHostToolCall: func(acp.ResolveHostToolCallOptions) *acp.ResolvedHostToolCall { return nil },
			})
		}},
		{"claudecode", func(m harness.MintBridgeTokenCallback) (harness.Harness, error) {
			return claudecode.New(claudecode.Settings{MintBridgeToken: m}) //nolint:staticcheck // the deprecated setting is the subject
		}},
		{"codex", func(m harness.MintBridgeTokenCallback) (harness.Harness, error) {
			return codex.New(codex.Settings{MintBridgeToken: m}), nil //nolint:staticcheck // the deprecated setting is the subject
		}},
		{"cursor", func(m harness.MintBridgeTokenCallback) (harness.Harness, error) {
			return cursor.CreateCursor(cursor.Settings{MintBridgeToken: m}) //nolint:staticcheck // the deprecated setting is the subject
		}},
		{"deepagents", func(m harness.MintBridgeTokenCallback) (harness.Harness, error) {
			return deepagents.CreateDeepAgents(deepagents.Settings{MintBridgeToken: m}), nil //nolint:staticcheck // the deprecated setting is the subject
		}},
		{"fx", func(m harness.MintBridgeTokenCallback) (harness.Harness, error) {
			return fx.CreateFx(fx.Settings{MintBridgeToken: m}) //nolint:staticcheck // the deprecated setting is the subject
		}},
		{"githubcopilot", func(m harness.MintBridgeTokenCallback) (harness.Harness, error) {
			return githubcopilot.CreateGitHubCopilot(githubcopilot.Settings{MintBridgeToken: m}) //nolint:staticcheck // the deprecated setting is the subject
		}},
		{"grokbuild", func(m harness.MintBridgeTokenCallback) (harness.Harness, error) {
			return grokbuild.CreateGrokBuild(grokbuild.Settings{MintBridgeToken: m}) //nolint:staticcheck // the deprecated setting is the subject
		}},
		{"opencode", func(m harness.MintBridgeTokenCallback) (harness.Harness, error) {
			return opencode.CreateOpenCode(opencode.Settings{MintBridgeToken: m}) //nolint:staticcheck // the deprecated setting is the subject
		}},
	}
	log.SetOutput(io.Discard) // the "ignored setting" warning goes to the std logger
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	for _, a := range adapters {
		for _, v := range variants {
			t.Run(a.name+"/"+v.name, func(t *testing.T) {
				snap := gosnap.Take()
				var calls atomic.Int32
				h, err := a.build(v.fn(&calls))
				if err != nil {
					t.Fatalf("create: %v", err)
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				func() {
					defer func() {
						if r := recover(); r != nil {
							t.Errorf("DoStart panicked: %v", r)
						}
					}()
					sess, err := h.DoStart(ctx, harness.StartOptions{SessionID: "s", SessionWorkDir: "/w", SandboxSession: r117crharnessNoSandbox{}})
					if err == nil {
						// A runtime that needs no sandbox bridge (libfx) starts: it must stop cleanly.
						if derr := sess.DoDestroy(ctx); derr != nil {
							t.Errorf("destroy: %v", derr)
						}
					}
				}()
				cancel()
				if n := calls.Load(); n != 0 {
					t.Errorf("MintBridgeToken was called %d times: the setting is ignored", n)
				}
				snap.Settled(t)
			})
		}
	}
}

// The setting is ignored because nothing reads it for its value: every
// non-test reference below pkg/harness is the field declaration, a forward to
// another Settings of the same name, or an argument of the warning helper /
// the sandbox settings validator. A new read of the field (a call to it) fails
// here until it has a callback cell.
func TestR117crharnessMintBridgeTokenIsNeverCalled(t *testing.T) {
	fset := token.NewFileSet()
	var calls []string
	err := filepath.WalkDir(".", func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		f, perr := parser.ParseFile(fset, p, nil, 0)
		if perr != nil {
			return perr
		}
		ast.Inspect(f, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fn := c.Fun.(type) {
			case *ast.SelectorExpr:
				if fn.Sel.Name == "MintBridgeToken" {
					calls = append(calls, fset.Position(c.Pos()).String())
				}
			case *ast.Ident:
				if fn.Name == "mint" || fn.Name == "mintBridgeToken" {
					calls = append(calls, fset.Position(c.Pos()).String())
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) > 0 {
		t.Errorf("a MintBridgeToken callback is called at %v: it needs a callback cell (panic, Goexit, block)", calls)
	}
}
