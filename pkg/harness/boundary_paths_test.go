package harness

// W11a (harness): the sandbox work-directory containment boundary.
//
// Boundary: a SandboxConfig.WorkDir stays inside the sandbox default working
// directory, whichever function consumes it, and the per-session directory
// composed from the default directory, the harness id, the session id and the
// work directory never leaves the default directory, whatever the ids are.
// (TS normalizeSandboxWorkDir / resolveSessionWorkDir.)
//
// Paths (the entries): NormalizeSandboxWorkDir, ValidateSandboxBootstrapSettings
// and CreateSandboxBootstrapPlan, each fed every hostile and ordinary work
// directory of bhWorkDirs. The entries must agree on accept / reject (twin-path
// parity); every accepted directory, composed by ResolveSessionWorkDir with
// every id of bhIDs, must resolve inside the default directory. Every function
// of this package that consumes SandboxConfig.WorkDir is listed in
// bhConsumers with the entry it goes through; the registry test fails on a new
// one.
//
// A failure names the entry, the work directory and the composed path. To run
// one cell:
//
//	go test ./pkg/harness -run 'TestBoundaryPaths/<cell>' -v

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"go/ast"
	"go/parser"
	"go/token"
	"iter"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/posixpath"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// bhWorkDirs: the second field is whether the work directory is acceptable.
var bhWorkDirs = []struct {
	dir string
	ok  bool
}{
	{"work", true},
	{"a/b", true},
	{"a/./b", true},
	{"a/b/../c", true},
	{".", true},
	{"a//b", true},
	{"a/b/", true},
	{"..a", true},
	{"a..", true},
	{"%2e%2e", true},
	{"..", false},
	{"../x", false},
	{"a/../..", false},
	{"a/../../x", false},
	{"a/b/../../..", false},
	{"./..", false},
	{"./", false},
	{"", false},
	{"/abs", false},
	{"/", false},
	{`a\b`, false},
	{`..\x`, false},
	{"a\x00b", false},
	{"\x00", false},
}

// bhIDs are harness / session ids, including ones that would traverse.
var bhIDs = []string{"h", "s-1", "..", ".", "", "../x", "a/b", `a\b`, "x/../..", "%", "é", "a\x00b", "../../etc"}

// bhInside reports whether p is the default directory or below it.
func bhInside(def, p string) bool {
	def = posixpath.Normalize(def)
	p = posixpath.Normalize(p)
	return p == def || strings.HasPrefix(p, strings.TrimSuffix(def, "/")+"/")
}

type bhEntry struct {
	name string
	// run returns the normalized work directory (when it accepts) and the error.
	run func(dir string) (string, error)
}

func bhEntries() []bhEntry {
	return []bhEntry{
		{"NormalizeSandboxWorkDir", func(dir string) (string, error) { return NormalizeSandboxWorkDir(dir) }},
		{"ValidateSandboxBootstrapSettings", func(dir string) (string, error) {
			// an empty WorkDir means "not set" for the config entries; the cell
			// for "" is judged by NormalizeSandboxWorkDir alone.
			err := ValidateSandboxBootstrapSettings(SandboxConfig{WorkDir: dir})
			if err != nil {
				return "", err
			}
			return dir, nil
		}},
		{"CreateSandboxBootstrapPlan", func(dir string) (string, error) {
			plan, err := CreateSandboxBootstrapPlan(nil, SandboxConfig{WorkDir: dir})
			return plan.WorkDir, err
		}},
	}
}

func TestBoundaryPaths(t *testing.T) {
	const def = "/home/sandbox/work"
	for _, c := range bhWorkDirs {
		for _, e := range bhEntries() {
			if c.dir == "" && e.name != "NormalizeSandboxWorkDir" {
				continue // "" is "not set" for a config
			}
			t.Run(e.name+"/"+strings.NewReplacer("/", "_", "\x00", "NUL", `\`, "BS").Replace("dir "+c.dir), func(t *testing.T) {
				got, err := e.run(c.dir)
				if (err == nil) != c.ok {
					t.Fatalf("boundary harness-workdir, entry %s, workDir %q: err = %v, want accepted = %v (a work directory must stay inside the sandbox default directory)", e.name, c.dir, err, c.ok)
				}
				if err != nil {
					return
				}
				for _, id := range bhIDs {
					for _, sid := range []string{"s", id} {
						composed := ResolveSessionWorkDir(def, id, sid, got)
						if !bhInside(def, composed) {
							t.Errorf("entry %s, workDir %q (normalized %q), harnessID %q, sessionID %q: session directory %q is outside the default directory %q", e.name, c.dir, got, id, sid, composed, def)
						}
					}
				}
			})
		}
	}
	// No work directory: the directory is derived from the ids and must stay inside.
	t.Run("derived from ids", func(t *testing.T) {
		for _, h := range bhIDs {
			for _, s := range bhIDs {
				composed := ResolveSessionWorkDir(def, h, s, "")
				if !bhInside(def, composed) || composed == def {
					t.Errorf("harnessID %q, sessionID %q: session directory %q must be a strict child of %q", h, s, composed, def)
				}
			}
		}
	})
}

// bhConsumers lists the functions of this package that consume
// SandboxConfig.WorkDir (call one of the entries), with the entry each goes
// through. Entries the table above checks cover them.
var bhConsumers = map[string]string{
	"NewAgent":                         "ValidateSandboxBootstrapSettings",
	"Agent.acquireSandboxSession":      "CreateSandboxBootstrapPlan",
	"PrepareSandboxForHarness":         "ValidateSandboxBootstrapSettings",
	"PrepareHarnessSandboxTemplate":    "ValidateSandboxBootstrapSettings",
	"CreateHarnessSandboxTemplate":     "ValidateSandboxBootstrapSettings",
	"ValidateSandboxBootstrapSettings": "NormalizeSandboxWorkDir",
	"CreateSandboxBootstrapPlan":       "NormalizeSandboxWorkDir",
}

func TestBoundaryPathsConsumerRegistry(t *testing.T) {
	entries := map[string]bool{}
	for _, e := range bhEntries() {
		entries[e.name] = true
	}
	files := bhParseFiles(t, ".")
	found := map[string]string{}
	for range 1 {
		for _, file := range files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				name := fn.Name.Name
				if fn.Recv != nil && len(fn.Recv.List) == 1 {
					rt := fn.Recv.List[0].Type
					if star, ok := rt.(*ast.StarExpr); ok {
						rt = star.X
					}
					if id, ok := rt.(*ast.Ident); ok {
						name = id.Name + "." + name
					}
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok {
						if id, ok := call.Fun.(*ast.Ident); ok && entries[id.Name] && id.Name != fn.Name.Name {
							if _, seen := found[name]; !seen || id.Name == "ValidateSandboxBootstrapSettings" {
								found[name] = id.Name
							}
						}
					}
					return true
				})
			}
		}
	}
	var names []string
	for n := range found {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if _, ok := bhConsumers[n]; !ok {
			t.Errorf("%s (pkg/harness) calls %s, so it consumes SandboxConfig.WorkDir, but is not in bhConsumers (pkg/harness/boundary_paths_test.go): add  %q: %q,  and make sure the entry is in bhEntries", n, found[n], n, found[n])
		}
	}
	for n := range bhConsumers {
		if _, ok := found[n]; !ok {
			t.Errorf("bhConsumers lists %s, which no longer calls a work-directory entry: remove or rename the line", n)
		}
	}
}

// bhParseFiles parses the non-test Go files of dir.
func bhParseFiles(t *testing.T, dir string) map[string]*ast.File {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		files[name] = f
	}
	return files
}

// ---- boundary 2: work-directory paths never reach the consumer ----
//
// The session work directory is stripped from every consumer-facing part. The
// twin paths: StripWorkDir on a whole ToolInputDeltaPart / ToolCallPart /
// ToolResultPart / FileChangePart, and the streaming NewToolInputWorkDirStripper
// that sees the same tool input in chunks. Oracle: for every text and every way
// of cutting it into chunks, the concatenated streamed deltas equal the
// whole-part result, and no output still contains the directory followed by a
// path boundary.
//
// Other harness boundaries and where they are tabled (a boundary with one
// enforcing path gets its reason here):
//   - workspace containment of the remote file tools (six tools): fx/boundary_paths_test.go
//     (package fx: fx imports this package, so an in-package test cannot reach it);
//   - home-relative skills and instructions paths (two entries): harnessutil/boundary_paths_test.go;
//   - bridge authentication: every connection goes through bridge.dial (Dial,
//     OpenBridgeWebSocket and NewBridgeConnectFunc all end there), so the
//     enforcement has one implementation; what can differ per adapter is
//     whether the adapter hands the key to it: TestBoundaryPathsBridgeAuthSites;
//   - inbound bridge frames: one decoder (bridge.DecodeOutbound, which runs the
//     secure-JSON check first); the claudecode and acp decoders call it
//     before their own checks;
//   - tool filtering (ResolveToolFiltering) and permission resolution
//     (ResolvePermissionMode, ResolveCustomToolApproval): one implementation
//     that every caller reaches through the same function;
//   - bridge sandbox settings (ValidateBridgeSandboxSettings): configuration
//     validation, called once by each of the five bridge adapters;
//   - credential masking (MaskSandboxCredentials) and RedactSecrets (libfx
//     authorizer, in an internal package): one implementation each, applied
//     to headers and body in one function;
//   - error formatting (FormatBridgeError, GetHarnessErrorMessage,
//     ErrorValueMessage): one path per value kind, covered by the W4 kind matrices.

func bhStreamStrip(t *testing.T, workDir string, chunks []string) string {
	t.Helper()
	strip := NewToolInputWorkDirStripper(workDir)
	var out strings.Builder
	emit := func(parts []StreamPart) {
		for _, p := range parts {
			if d, ok := p.(*ToolInputDeltaPart); ok {
				out.WriteString(d.Delta)
			}
		}
	}
	emit(strip(&ToolInputStartPart{ID: "i1"}))
	for _, c := range chunks {
		emit(strip(&ToolInputDeltaPart{ID: "i1", Delta: c}))
	}
	emit(strip(&ToolInputEndPart{ID: "i1"}))
	return out.String()
}

func TestBoundaryPathsWorkDirStripping(t *testing.T) {
	const wd = "/home/sandbox/work/s1"
	texts := []string{
		wd + "/src/a.go",
		"cat " + wd + "/a && ls " + wd,
		wd,
		wd + "x/other",
		"prefix" + wd + "/a",
		`{"path":"` + wd + `/dir/file.txt","other":"` + wd + `"}`,
		"no directory here",
		wd + "/" + wd + "/nested",
		"end with " + wd,
		"é" + wd + "/ü",
	}
	for _, text := range texts {
		whole := StripWorkDir(&ToolInputDeltaPart{ID: "i1", Delta: text}, wd).(*ToolInputDeltaPart).Delta
		call := StripWorkDir(&ToolCallPart{Input: text}, wd).(*ToolCallPart).Input
		file := StripWorkDir(&FileChangePart{Path: text}, wd).(*FileChangePart).Path
		result := StripWorkDir(&ToolResultPart{Result: text}, wd).(*ToolResultPart).Result
		if call != whole || file != whole || result != whole {
			t.Errorf("text %q: StripWorkDir differs by part type: delta %q, call %q, file %q, result %v", text, whole, call, file, result)
		}
		// every two-way cut and the one-byte-chunk cut (cuts inside a rune are skipped)
		var cuts [][]string
		for i := 0; i <= len(text); i++ {
			cuts = append(cuts, []string{text[:i], text[i:]})
		}
		var single []string
		for _, r := range text {
			single = append(single, string(r))
		}
		cuts = append(cuts, single)
		for _, chunks := range cuts {
			if got := bhStreamStrip(t, wd, chunks); got != whole {
				t.Errorf("boundary harness-workdir-strip, text %q, chunks %q: streamed %q, whole-part %q (the twin paths must agree)", text, chunks, got, whole)
				break
			}
		}
	}
}

// ---- boundary 2 (turn level): every path that hands a tool call, input, result or file path to the consumer ----
//
// Enforcing paths (run_prompt.go; the TS sites in run-prompt.ts are in the
// brackets): the main part loop's StripWorkDir (1082) for runtime tool calls,
// results and file changes; the streaming tool-input stripper (1065); the
// parsed arguments of a validated host tool call (1777); a host tool's
// synchronous result echo (656); a generator host tool's preliminary results
// (905); the result of a custom tool approved on a continuation (1620); the
// outcome of a host tool that finished while the turn was suspending
// (publishSuspendedOutcomes, TS enqueueHostToolOutcome). The oracle for every
// path is the same: no byte of what the consumer sees (the stream chunks and
// the steps of the result) contains the session work directory. Callbacks see
// the raw values on purpose (r47) and are not part of the oracle.

const bhTurnWorkDir = "/work/session-1"

var bhStop = FinishReason{Unified: FinishReasonStop}

func bhConsumerView(t *testing.T, chunks []provider.StreamChunk, res interface{ Steps() []types.StepResult }) string {
	t.Helper()
	var sb strings.Builder
	// A directory cut across two input deltas is invisible per chunk: the
	// consumer concatenates the deltas of one tool input.
	inputs := map[string]*strings.Builder{}
	for _, c := range chunks {
		if c.Type == provider.ChunkTypeToolInputDelta {
			if inputs[c.ID] == nil {
				inputs[c.ID] = &strings.Builder{}
			}
			inputs[c.ID].WriteString(c.Text)
		}
	}
	for id, in := range inputs {
		sb.WriteString("tool-input " + id + ": " + in.String() + "\n")
	}
	for _, c := range chunks {
		b, err := json.Marshal(c)
		if err != nil {
			b = []byte(fmt.Sprintf("%+v", c))
		}
		sb.Write(b)
		sb.WriteByte('\n')
	}
	for _, st := range res.Steps() {
		b, err := json.Marshal(st)
		if err != nil {
			b = []byte(fmt.Sprintf("%+v", st))
		}
		sb.Write(b)
		sb.WriteByte('\n')
	}
	return sb.String()
}

type bhTurnPath struct {
	name string
	// want is a substring the consumer view must contain (the stripped form),
	// so a path that emits nothing fails the row instead of passing it.
	want string
	run  func(t *testing.T) (chunks []provider.StreamChunk, res interface{ Steps() []types.StepResult })
}

func bhRunPrompt(t *testing.T, in runPromptInput) ([]provider.StreamChunk, interface{ Steps() []types.StepResult }) {
	t.Helper()
	in.SandboxSession = testSandbox()
	in.SessionWorkDir = bhTurnWorkDir
	out := runPrompt(context.Background(), in)
	chunks := drainRunPrompt(t, out)
	return chunks, out.Result
}

func bhHostTool(name string, exec func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error)) map[string]types.Tool {
	return map[string]types.Tool{name: {Name: name, Parameters: map[string]interface{}{"type": "object"}, Execute: exec}}
}

func bhTurnPaths() []bhTurnPath {
	wd := bhTurnWorkDir
	finish := func(emit func(StreamPart)) {
		emit(&FinishStepPart{FinishReason: bhStop, Usage: stringUsage(1, 1)})
		emit(&FinishPart{FinishReason: bhStop, TotalUsage: stringUsage(1, 1)})
	}
	return []bhTurnPath{
		{"runtime tool call input and result", "a.go", func(t *testing.T) ([]provider.StreamChunk, interface{ Steps() []types.StepResult }) {
			m := newScriptedHarness(func(emit func(StreamPart)) {
				emit(&StreamStartPart{})
				emit(&ToolCallPart{ToolCallID: "n1", ToolName: "Read", Input: `{"file_path":"` + wd + `/a.go"}`, ProviderExecuted: true, Dynamic: true})
				emit(&ToolResultPart{ToolCallID: "n1", ToolName: "Read", Result: map[string]interface{}{"files": []interface{}{wd + "/a.go", map[string]interface{}{"p": wd}}}, Dynamic: true})
				finish(emit)
			}, nil)
			return bhRunPrompt(t, runPromptInput{Harness: m.harness, Session: m.session, Prompt: TextPrompt("go")})
		}},
		{"runtime tool input deltas cut inside the directory", "a.go", func(t *testing.T) ([]provider.StreamChunk, interface{ Steps() []types.StepResult }) {
			m := newScriptedHarness(func(emit func(StreamPart)) {
				emit(&StreamStartPart{})
				emit(&ToolInputStartPart{ID: "i1", ToolName: "Read", ProviderExecuted: true, Dynamic: true})
				full := `{"file_path":"` + wd + `/a.go"}`
				cut := strings.Index(full, wd) + len(wd)/2
				emit(&ToolInputDeltaPart{ID: "i1", Delta: full[:cut]})
				emit(&ToolInputDeltaPart{ID: "i1", Delta: full[cut:]})
				emit(&ToolInputEndPart{ID: "i1"})
				emit(&ToolCallPart{ToolCallID: "i1", ToolName: "Read", Input: full, ProviderExecuted: true, Dynamic: true})
				emit(&ToolResultPart{ToolCallID: "i1", ToolName: "Read", Result: "ok", Dynamic: true})
				finish(emit)
			}, nil)
			return bhRunPrompt(t, runPromptInput{Harness: m.harness, Session: m.session, Prompt: TextPrompt("go")})
		}},
		{"file change", "", func(t *testing.T) ([]provider.StreamChunk, interface{ Steps() []types.StepResult }) {
			m := newScriptedHarness(func(emit func(StreamPart)) {
				emit(&StreamStartPart{})
				emit(&FileChangePart{Event: "add", Path: wd + "/new.txt"})
				finish(emit)
			}, nil)
			return bhRunPrompt(t, runPromptInput{Harness: m.harness, Session: m.session, Prompt: TextPrompt("go")})
		}},
		{"host tool: validated call arguments and echoed result", "out.txt", func(t *testing.T) ([]provider.StreamChunk, interface{ Steps() []types.StepResult }) {
			tools := bhHostTool("scan", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return wd + "/out.txt", nil
			})
			m := newScriptedHarness(func(emit func(StreamPart)) {
				emit(&StreamStartPart{})
				emit(&ToolCallPart{ToolCallID: "c1", ToolName: "scan", Input: `{"path":"` + wd + `/in.txt"}`})
			}, func(sub ToolResultSubmission, emit func(StreamPart)) {
				emit(&ToolResultPart{ToolCallID: "c1", ToolName: "scan", Result: sub.Output})
				finish(emit)
			})
			return bhRunPrompt(t, runPromptInput{Harness: m.harness, Session: m.session, Prompt: TextPrompt("go"), Tools: tools, ActiveTools: tools})
		}},
		{"host tool: preliminary results", "a.txt", func(t *testing.T) ([]provider.StreamChunk, interface{ Steps() []types.StepResult }) {
			tools := map[string]types.Tool{"scan": {Name: "scan", Parameters: map[string]interface{}{"type": "object"},
				Execute: types.StreamingExecutor(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) iter.Seq2[interface{}, error] {
					return func(yield func(interface{}, error) bool) {
						if !yield(map[string]any{"path": wd + "/a.txt"}, nil) {
							return
						}
						yield(map[string]any{"path": wd + "/b.txt"}, nil)
					}
				})}}
			m := newScriptedHarness(func(emit func(StreamPart)) {
				emit(&StreamStartPart{})
				emit(&ToolCallPart{ToolCallID: "c1", ToolName: "scan", Input: "{}"})
			}, func(sub ToolResultSubmission, emit func(StreamPart)) {
				emit(&ToolResultPart{ToolCallID: "c1", ToolName: "scan", Result: sub.Output})
				finish(emit)
			})
			return bhRunPrompt(t, runPromptInput{Harness: m.harness, Session: m.session, Prompt: TextPrompt("go"), Tools: tools, ActiveTools: tools})
		}},
		{"host tool: approved on a continuation", "out.txt", func(t *testing.T) ([]provider.StreamChunk, interface{ Steps() []types.StepResult }) {
			tools := bhHostTool("weather", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return wd + "/out.txt", nil
			})
			m := newMockHarness(mockHarnessOptions{continueScript: func(func(string, interface{})) []StreamPart {
				return []StreamPart{
					&FinishStepPart{FinishReason: bhStop, Usage: stringUsage(1, 1)},
					&FinishPart{FinishReason: bhStop, TotalUsage: stringUsage(1, 1)},
				}
			}})
			return bhRunPrompt(t, runPromptInput{
				Harness: m.harness, Session: m.session, Mode: "continue", Tools: tools, ActiveTools: tools,
				PendingToolApprovals:      []PendingToolApproval{{ApprovalID: "a1", ToolCallID: "c1", ToolName: "weather", Input: `{"path":"` + wd + `/in.txt"}`, Kind: PendingToolApprovalCustom}},
				ToolApprovalContinuations: []types.ToolApprovalResponseContent{{ApprovalID: "a1", ToolCallID: "c1", Approved: true}},
			})
		}},
		{"host tool: finished while the turn was suspending", "done.txt", func(t *testing.T) ([]provider.StreamChunk, interface{ Steps() []types.StepResult }) {
			started, release, finishCh, suspendCalled := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
			// the agent resolves its own session work directory from the sandbox
			suspendWD := ""
			tool := types.Tool{Name: "research", Parameters: map[string]any{"type": "object"},
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					close(started)
					testwait.Recv(t, release)
					return suspendWD + "/done.txt", nil
				}}
			var once sync.Once
			m := newMockHarness(mockHarnessOptions{
				script: func(func(string, interface{})) []StreamPart {
					return []StreamPart{&StreamStartPart{}, &ToolCallPart{ToolCallID: "call_1", ToolName: "research", Input: "{}"}}
				},
				promptDone: func() <-chan struct{} {
					select {
					case <-finishCh:
						return nil
					default:
						return finishCh
					}
				},
				doSuspendTurn: func(context.Context) (*ContinueTurnState, error) {
					once.Do(func() { close(suspendCalled); close(finishCh) })
					return NewContinueTurnState("mock", map[string]any{})
				},
			})
			a, session := newTestAgent(t, m, map[string]types.Tool{"research": tool}, Callbacks{}, nil)
			suspendWD = session.GetSessionWorkDir()
			if suspendWD == "" {
				t.Fatal("the agent session has no work directory: the row tests nothing")
			}
			bhSuspendWD = suspendWD
			res, err := a.Stream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "go", HarnessSession: session}})
			if err != nil {
				t.Fatal(err)
			}
			testwait.Recv(t, started)
			done := make(chan error, 1)
			go func() { _, err := session.SuspendTurn(context.Background()); done <- err }()
			testwait.Recv(t, suspendCalled)
			close(release)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			var chunks []provider.StreamChunk
			stream := res.Stream()
			for {
				c, err := stream.Next()
				if err != nil {
					break
				}
				chunks = append(chunks, *c)
			}
			return chunks, res
		}},
	}
}

// bhSuspendWD is the work directory the agent-driven row resolved.
var bhSuspendWD string

func TestBoundaryPathsWorkDirTurns(t *testing.T) {
	for _, p := range bhTurnPaths() {
		t.Run(p.name, func(t *testing.T) {
			bhSuspendWD = ""
			chunks, res := p.run(t)
			view := bhConsumerView(t, chunks, res)
			if bhSuspendWD != "" && strings.Contains(view, bhSuspendWD) {
				t.Errorf("boundary harness-workdir-strip, path %q: the consumer view still contains the session work directory %q:\n%s", p.name, bhSuspendWD, view)
			}
			if p.want != "" && !strings.Contains(view, p.want) {
				t.Fatalf("the consumer never saw %q: the row tests nothing\n%s", p.want, view)
			}
			if strings.Contains(view, bhTurnWorkDir) {
				t.Errorf("boundary harness-workdir-strip, path %q: the consumer view still contains the session work directory %q:\n%s", p.name, bhTurnWorkDir, view)
			}
		})
	}
}

// bhBridgeAdapters: the adapters that run a bridge, and how many connect sites
// (fresh start, resume) each has. A new connect site or a new adapter fails the
// test and names the line to change.
var bhBridgeAdapters = map[string]int{"claudecode": 2, "codex": 2, "opencode": 2, "deepagents": 2, "acp": 2}

// TestBoundaryPathsBridgeAuthSites: every site that connects to a bridge hands
// the session's private key to bridge.NewBridgeConnectFunc (a site that omits
// it connects without answering the bridge's challenge), and every adapter
// hands the public key to the launcher.
func TestBoundaryPathsBridgeAuthSites(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		dir := e.Name()
		if !e.IsDir() || dir == "bridge" || dir == "testdata" || dir == "internal" || dir == "bridges" {
			continue
		}
		fset := token.NewFileSet()
		pkgs := map[string]*ast.File{}
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			parsed, err := parser.ParseFile(fset, f, nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", f, err)
			}
			pkgs[f] = parsed
		}
		sites, withKey, publicKey := 0, 0, 0
		for f, file := range pkgs {
			ast.Inspect(file, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.CallExpr:
					sel, ok := x.Fun.(*ast.SelectorExpr)
					if !ok || sel.Sel.Name != "NewBridgeConnectFunc" {
						return true
					}
					sites++
					found := false
					for _, arg := range x.Args {
						if lit, ok := arg.(*ast.CompositeLit); ok {
							for _, el := range lit.Elts {
								if kv, ok := el.(*ast.KeyValueExpr); ok {
									if id, ok := kv.Key.(*ast.Ident); ok && id.Name == "AuthPrivateKey" {
										found = true
									}
								}
							}
						}
					}
					if found {
						withKey++
					} else {
						t.Errorf("%s:%d: NewBridgeConnectFunc without AuthPrivateKey: this connection never answers the bridge's challenge", f, fset.Position(x.Pos()).Line)
					}
				case *ast.KeyValueExpr:
					if id, ok := x.Key.(*ast.Ident); ok && id.Name == "AuthPublicKey" {
						publicKey++
					}
				}
				return true
			})
		}
		want, listed := bhBridgeAdapters[dir]
		switch {
		case !listed && sites > 0:
			t.Errorf("pkg/harness/%s has %d bridge connect sites but is not in bhBridgeAdapters: add  %q: %d,", dir, sites, dir, sites)
		case listed && sites != want:
			t.Errorf("pkg/harness/%s has %d bridge connect sites, bhBridgeAdapters says %d: update the count after checking the new site passes AuthPrivateKey", dir, sites, want)
		}
		if listed && publicKey == 0 {
			t.Errorf("pkg/harness/%s never passes AuthPublicKey to the launcher: the bridge would start without a key to verify", dir)
		}
		_ = withKey
	}
}
