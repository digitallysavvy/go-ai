//go:build unix

package toolbash

// Ports of cases of packages/tool-bash/src/bash-tool.test.ts. TS runs against
// sandbox-just-bash's restricted session; Go uses the restricted local
// sandbox session from newSandbox (a real directory tree, real bash) or, for
// the cases that end a process (timeout, cancellation) and for scripted
// results, an in-memory process that never signals anything: Kill only
// releases its Wait.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// tsProc is an in-memory sandbox process. With hold set, Wait blocks until
// Kill (the tool kills a process it stops); otherwise it returns at once.
type tsProc struct {
	out, errOut string
	exit        int
	hold        bool

	done   chan struct{}
	once   sync.Once
	mu     sync.Mutex
	killed int
}

func newTSProc(out, errOut string, exit int, hold bool) *tsProc {
	return &tsProc{out: out, errOut: errOut, exit: exit, hold: hold, done: make(chan struct{})}
}

func (p *tsProc) PID() int              { return 0 }
func (p *tsProc) Stdout() io.Reader     { return strings.NewReader(p.out) }
func (p *tsProc) Stderr() io.Reader     { return strings.NewReader(p.errOut) }
func (p *tsProc) ExitCode() (int, bool) { return p.exit, !p.hold }
func (p *tsProc) Wait() (providerutils.SandboxProcessResult, error) {
	if p.hold {
		select {
		case <-p.done:
		case <-time.After(10 * time.Second): // watchdog: the tool must have killed the process
			return providerutils.SandboxProcessResult{}, errors.New("watchdog: the tool never killed the held process")
		}
	}
	return providerutils.SandboxProcessResult{ExitCode: p.exit}, nil
}
func (p *tsProc) Kill() error {
	p.mu.Lock()
	p.killed++
	p.mu.Unlock()
	p.once.Do(func() { close(p.done) })
	return nil
}
func (p *tsProc) kills() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.killed
}

// tsSandbox is a SandboxSession whose Spawn is scripted and recorded. Every
// other method is a failing stub: the tool must not call it.
type tsSandbox struct {
	providerutils.SandboxSession
	description string

	mu     sync.Mutex
	spawns []providerutils.SandboxProcessOptions
	ctxs   []context.Context
	runs   []providerutils.SandboxProcessOptions
	writes int
	procs  []*tsProc
	next   func(n int, opts providerutils.SandboxProcessOptions) *tsProc
}

func (s *tsSandbox) Description() string { return s.description }
func (s *tsSandbox) Run(_ context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	s.mu.Lock()
	s.runs = append(s.runs, opts)
	s.mu.Unlock()
	return providerutils.SandboxRunResult{}, nil
}
func (s *tsSandbox) WriteTextFile(context.Context, providerutils.SandboxWriteTextFileOptions) error {
	s.mu.Lock()
	s.writes++
	s.mu.Unlock()
	return nil
}
func (s *tsSandbox) Spawn(ctx context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxProcess, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.spawns = append(s.spawns, opts)
	s.ctxs = append(s.ctxs, ctx)
	p := s.next(len(s.spawns), opts)
	s.procs = append(s.procs, p)
	return p, nil
}

func tsExec(ctx context.Context, tool types.Tool, sb providerutils.SandboxSession, command string) (Output, error) {
	v, err := tool.Execute(ctx, map[string]interface{}{"command": command}, types.ToolExecutionOptions{ToolCallID: "test-call", ExperimentalSandbox: sb})
	out, _ := v.(Output)
	return out, err
}

// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > uses a custom sandbox session and forwards cancellation
//
// Go idiom: the tool starts the command with Spawn (not Run) and bounds the
// output itself, so the TS `maxOutputLength: 30_000` option of run is not
// sent; the cancellation is the context passed to Spawn, which ends with the
// caller's context. The working directory is created with one setup Run.
func TestTSBashToolUsesCustomSandboxSessionAndForwardsCancellation(t *testing.T) {
	sb := &tsSandbox{description: "Custom sandbox with Python and network access.", next: func(int, providerutils.SandboxProcessOptions) *tsProc {
		return newTSProc("custom", "", 0, false)
	}}
	tool, err := CreateBashTool(context.Background(), Options{WorkingDirectory: "/app"})
	if err != nil {
		t.Fatal(err)
	}
	if sb.writes != 0 {
		t.Fatalf("writeTextFile called %d times", sb.writes)
	}
	if d := tool.DescriptionFunc(context.Background(), types.ToolDescriptionOptions{ExperimentalSandbox: sb}); !strings.Contains(d, sb.description) {
		t.Fatalf("description %q lacks %q", d, sb.description)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got, err := tsExec(ctx, tool, sb, "python script.py")
	if err != nil || got != (Output{Stdout: "custom"}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if sb.writes != 0 {
		t.Fatalf("writeTextFile called %d times", sb.writes)
	}
	if len(sb.spawns) != 1 || sb.spawns[0].Command != "python script.py" || sb.spawns[0].WorkingDirectory != "/app" {
		t.Fatalf("spawns = %+v", sb.spawns)
	}
	spawnCtx := sb.ctxs[0]
	if spawnCtx.Err() != nil {
		t.Fatal("the spawn context ended before the caller cancelled")
	}
	cancel()
	select {
	case <-spawnCtx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("cancelling the caller's context did not reach the context passed to Spawn")
	}
}

// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > shares files across tools using the same session without resetting them
func TestTSBashToolSharesFilesAcrossToolsUsingTheSameSession(t *testing.T) {
	ctx := context.Background()
	sb, _ := newSandbox(t)
	if err := sb.WriteTextFile(ctx, providerutils.SandboxWriteTextFileOptions{Path: "input.txt", Content: "hello"}); err != nil {
		t.Fatal(err)
	}
	first, _ := CreateBashTool(ctx, Options{})
	execBash(t, first, sb, "cp input.txt report.txt")
	second, _ := CreateBashTool(ctx, Options{})
	if got := execBash(t, second, sb, "cat report.txt"); got != (Output{Stdout: "hello"}) {
		t.Fatalf("second tool sees %+v", got)
	}
	got, err := sb.ReadTextFile(ctx, providerutils.SandboxReadTextFileOptions{Path: "report.txt"})
	if err != nil || got == nil || *got != "hello" {
		t.Fatalf("report.txt = %v, %v", got, err)
	}
}

// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > propagates an aborted command with timeout %s
//
// Go idiom: the abort reason is the context's cause (context.WithCancelCause).
func TestTSBashToolPropagatesAnAbortedCommand(t *testing.T) {
	for _, timeoutMs := range []*int{nil, intPtr(1_000)} {
		sb, _ := newSandbox(t)
		tool, err := CreateBashTool(context.Background(), Options{TimeoutMs: timeoutMs})
		if err != nil {
			t.Fatal(err)
		}
		reason := errors.New("Cancelled")
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(reason)
		if _, err := tsExec(ctx, tool, sb, "echo hello"); !errors.Is(err, reason) {
			t.Fatalf("timeout %v: err = %v, want the cancel reason %q", timeoutMs, err, reason)
		}
	}
}

// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > times out commands with a caller signal: %s
//
// Go idiom: the command is an in-memory process that holds until the tool
// kills it, so nothing is signalled; the TS marker file (a command that must
// not finish) is the held process never completing: it is killed once. The
// caller signal is a caller context.
func TestTSBashToolTimesOutCommands(t *testing.T) {
	for _, withCaller := range []bool{false, true} {
		sb := &tsSandbox{next: func(n int, _ providerutils.SandboxProcessOptions) *tsProc {
			if n == 1 {
				return newTSProc("", "", 0, true)
			}
			return newTSProc("hello\n", "", 0, false)
		}}
		tool, err := CreateBashTool(context.Background(), Options{TimeoutMs: intPtr(50)})
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		if withCaller {
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			defer cancel()
		}
		got, err := tsExec(ctx, tool, sb, "sleep 1; echo finished > marker.txt")
		if err != nil || got != (Output{ExitCode: 124}) {
			t.Fatalf("withCaller %v: got %+v, %v; want {\"\" \"\" 124}", withCaller, got, err)
		}
		if k := sb.procs[0].kills(); k != 1 {
			t.Fatalf("withCaller %v: the timed-out command was killed %d times, want 1", withCaller, k)
		}
		if ctx.Err() != nil {
			t.Fatalf("withCaller %v: the tool cancelled the caller's context", withCaller)
		}
		// Each execution gets a fresh timeout, even after a previous one expires.
		if got, err := tsExec(ctx, tool, sb, "echo hello"); err != nil || got != (Output{Stdout: "hello\n"}) {
			t.Fatalf("withCaller %v: after the timeout got %+v, %v", withCaller, got, err)
		}
	}
}

// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > preserves caller cancellation before the timeout expires
func TestTSBashToolPreservesCallerCancellationBeforeTheTimeout(t *testing.T) {
	sb := &tsSandbox{next: func(int, providerutils.SandboxProcessOptions) *tsProc { return newTSProc("", "", 0, true) }}
	tool, err := CreateBashTool(context.Background(), Options{TimeoutMs: intPtr(1_000)})
	if err != nil {
		t.Fatal(err)
	}
	reason := errors.New("Cancelled by caller")
	ctx, cancel := context.WithCancelCause(context.Background())
	time.AfterFunc(20*time.Millisecond, func() { cancel(reason) })
	start := time.Now()
	_, err = tsExec(ctx, tool, sb, "sleep 1")
	if err != reason {
		t.Fatalf("err = %v, want the caller's reason (identity)", err)
	}
	if time.Since(start) >= time.Second {
		t.Fatalf("returned after %v: the timeout, not the caller's cancellation, ended the command", time.Since(start))
	}
}

// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > executes pipelines against existing files and exposes generated files
func TestTSBashToolExecutesPipelinesAgainstExistingFiles(t *testing.T) {
	ctx := context.Background()
	sb, _ := newSandbox(t)
	if err := sb.WriteTextFile(ctx, providerutils.SandboxWriteTextFileOptions{Path: "data/words.txt", Content: "pear\napple\npear\n"}); err != nil {
		t.Fatal(err)
	}
	tool, _ := CreateBashTool(ctx, Options{})
	if got := execBash(t, tool, sb, "cat data/words.txt | sort | uniq > report.txt"); got != (Output{}) {
		t.Fatalf("pipeline = %+v", got)
	}
	report, err := sb.ReadTextFile(ctx, providerutils.SandboxReadTextFileOptions{Path: "report.txt"})
	if err != nil || report == nil || *report != "apple\npear\n" {
		t.Fatalf("report.txt = %v, %v", report, err)
	}
	if got := execBash(t, tool, sb, "cat report.txt"); got != (Output{Stdout: "apple\npear\n"}) {
		t.Fatalf("cat report.txt = %+v", got)
	}
}

// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > keeps separate sessions independent
func TestTSBashToolKeepsSeparateSessionsIndependent(t *testing.T) {
	ctx := context.Background()
	firstSandbox, _ := newSandbox(t)
	secondSandbox, _ := newSandbox(t)
	first, _ := CreateBashTool(ctx, Options{})
	second, _ := CreateBashTool(ctx, Options{})
	execBash(t, first, firstSandbox, "echo private > private.txt")
	if got := execBash(t, second, secondSandbox, "test -e private.txt"); got != (Output{ExitCode: 1}) {
		t.Fatalf("second session sees %+v", got)
	}
}

// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > resets shell state between calls while preserving files
func TestTSBashToolResetsShellStateBetweenCalls(t *testing.T) {
	sb, workDir := newSandbox(t)
	tool, _ := CreateBashTool(context.Background(), Options{})
	execBash(t, tool, sb, "mkdir subdir; cd subdir; export NAME=value; touch saved")
	got := execBash(t, tool, sb, `pwd; printf "name=%s\n" "$NAME"; test -f subdir/saved`)
	if got != (Output{Stdout: workDir + "\nname=\n"}) {
		t.Fatalf("state = %+v, want pwd %q, an empty NAME and the file kept", got, workDir)
	}
}

// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > still truncates output from older sandboxes that ignore the limit
//
// Go idiom: Go strings are UTF-8 and cannot hold the lone high surrogate the
// TS result ends in ("a\ud83d"); the tool drops a pair the cut would split
// (see TestR91toolsBashTruncationCountsUTF16), so stdout keeps "a" and the
// notice counts the same two omitted characters. The TS assertion that the
// kept text ends in the lone surrogate is not made.
func TestTSBashToolTruncatesOutputFromSandboxesThatIgnoreTheLimit(t *testing.T) {
	sb := &tsSandbox{next: func(int, providerutils.SandboxProcessOptions) *tsProc {
		return newTSProc("a😀b", "12345", 0, false)
	}}
	tool, _ := CreateBashTool(context.Background(), Options{MaxOutputLength: intPtr(2)})
	got, err := tsExec(context.Background(), tool, sb, "command")
	want := Output{
		Stdout: "a\n[Output truncated: 2 characters omitted.]",
		Stderr: "12\n[Output truncated: 3 characters omitted.]",
	}
	if err != nil || got != want {
		t.Fatalf("got %+v, %v; want %+v", got, err, want)
	}
}

// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > executes as a function tool in the standard AI SDK loop
func TestTSBashToolExecutesAsAFunctionToolInTheGenerateTextLoop(t *testing.T) {
	ctx := context.Background()
	sb, _ := newSandbox(t)
	if err := sb.WriteTextFile(ctx, providerutils.SandboxWriteTextFileOptions{Path: "message.txt", Content: "hello from bash"}); err != nil {
		t.Fatal(err)
	}
	bash, err := CreateBashTool(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	model := &testutil.MockLanguageModel{ToolSupport: true}
	model.DoGenerateFunc = func(_ context.Context, _ *provider.GenerateOptions) (*types.GenerateResult, error) {
		calls++
		if calls == 1 {
			return &types.GenerateResult{
				ToolCalls:    []types.ToolCall{{ID: "read-message", ToolName: "bash", Arguments: map[string]interface{}{"command": "cat message.txt"}}},
				FinishReason: types.FinishReasonToolCalls,
			}, nil
		}
		return &types.GenerateResult{Text: "The file says hello from bash.", FinishReason: types.FinishReasonStop}, nil
	}
	result, err := ai.GenerateText(ctx, ai.GenerateTextOptions{
		Model:               model,
		Tools:               []types.Tool{bash},
		Prompt:              "Read message.txt.",
		StopWhen:            []ai.StopCondition{ai.StepCountIs(2)},
		ExperimentalSandbox: sb,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "The file says hello from bash." {
		t.Fatalf("text = %q", result.Text)
	}
	if len(result.Steps) != 2 || len(result.Steps[0].ToolResults) != 1 {
		t.Fatalf("steps = %+v", result.Steps)
	}
	if out, ok := result.Steps[0].ToolResults[0].Result.(Output); !ok || out != (Output{Stdout: "hello from bash"}) {
		t.Fatalf("tool result = %#v", result.Steps[0].ToolResults[0].Result)
	}
	if len(model.GenerateCalls) != 2 {
		t.Fatalf("model calls = %d", len(model.GenerateCalls))
	}
	if tools := model.GenerateCalls[0].Tools; len(tools) != 1 || tools[0].Name != "bash" {
		t.Fatalf("first call tools = %+v", tools)
	}
	var found bool
	for _, m := range model.GenerateCalls[1].Prompt.Messages {
		if m.Role != types.RoleTool {
			continue
		}
		for _, c := range m.Content {
			r, ok := c.(types.ToolResultContent)
			if !ok || r.ToolCallID != "read-message" || r.ToolName != "bash" {
				continue
			}
			if r.Output == nil || r.Output.Type != types.ToolResultOutputJSON {
				t.Fatalf("tool-result output = %+v, want type json", r.Output)
			}
			raw, err := json.Marshal(r.Output.Value)
			var value map[string]interface{}
			if err != nil || json.Unmarshal(raw, &value) != nil || !reflect.DeepEqual(value, map[string]interface{}{"stdout": "hello from bash", "stderr": "", "exitCode": float64(0)}) {
				t.Fatalf("tool-result value = %s, %v", raw, err)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("second call prompt has no bash tool-result for read-message: %+v", model.GenerateCalls[1].Prompt.Messages)
	}
}
