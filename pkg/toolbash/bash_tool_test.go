//go:build unix

package toolbash

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/sandbox/local"
	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup/proctest"
	providerrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

func intPtr(v int) *int { return &v }

// newSandbox returns a restricted local sandbox session (the TS tests use
// sandbox-just-bash's restricted() session) rooted in a temp dir.
func newSandbox(t *testing.T) (providerutils.SandboxSession, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := local.NewProvider(local.Options{RootDir: root, HostEnv: []string{"PATH"}})
	session, err := p.CreateSession(context.Background(), harness.CreateSandboxSessionOptions{SessionID: t.Name()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Destroy(context.Background()) })
	return session.Restricted(), session.DefaultWorkingDirectory()
}

// recordingSandbox records the calls the tool makes.
type recordingSandbox struct {
	providerutils.SandboxSession
	description string
	mount       string
	mu          sync.Mutex
	runs        []providerutils.SandboxProcessOptions
	spawns      []providerutils.SandboxProcessOptions
	runFn       func(providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error)
	writes      int
}

func (r *recordingSandbox) WriteTextFile(ctx context.Context, opts providerutils.SandboxWriteTextFileOptions) error {
	r.mu.Lock()
	r.writes++
	r.mu.Unlock()
	return r.SandboxSession.WriteTextFile(ctx, opts)
}

func (r *recordingSandbox) Run(ctx context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	r.mu.Lock()
	r.runs = append(r.runs, opts)
	fn := r.runFn
	r.mu.Unlock()
	if fn != nil {
		return fn(opts)
	}
	if r.mount != "" {
		opts.Command = strings.Replace(opts.Command, "/isolated", r.mount+"/isolated", 1)
	}
	return r.SandboxSession.Run(ctx, opts)
}

func (r *recordingSandbox) Spawn(ctx context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxProcess, error) {
	r.mu.Lock()
	r.spawns = append(r.spawns, opts)
	r.mu.Unlock()
	if r.mount != "" {
		opts.WorkingDirectory = r.mount + opts.WorkingDirectory
	}
	return r.SandboxSession.Spawn(ctx, opts)
}

func (r *recordingSandbox) Description() string {
	if r.description != "" {
		return r.description
	}
	return "Custom sandbox with Python and network access."
}

func execBash(t *testing.T, tool types.Tool, sandbox providerutils.SandboxSession, command string) Output {
	t.Helper()
	out, err := tool.Execute(context.Background(), map[string]interface{}{"command": command}, types.ToolExecutionOptions{ToolCallID: "test-call", ExperimentalSandbox: sandbox})
	if err != nil {
		t.Fatalf("execute %q: %v", command, err)
	}
	return out.(Output)
}

func TestBashToolUsesSandboxDefaultWithoutSetupCommands(t *testing.T) {
	sb, workDir := newSandbox(t)
	rec := &recordingSandbox{SandboxSession: sb}
	tool, err := CreateBashTool(context.Background(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.runs)+len(rec.spawns) != 0 {
		t.Fatalf("setup commands ran: %v %v", rec.runs, rec.spawns)
	}
	description := tool.DescriptionFunc(context.Background(), types.ToolDescriptionOptions{ExperimentalSandbox: rec})
	if tool.Name != "bash" || !strings.Contains(description, "sandbox's default working directory") || !strings.Contains(description, rec.Description()) {
		t.Fatalf("tool = %q / %q", tool.Name, description)
	}
	if got := execBash(t, tool, rec, "pwd"); got != (Output{Stdout: workDir + "\n"}) {
		t.Fatalf("pwd = %+v", got)
	}
	if len(rec.spawns) != 1 || rec.spawns[0].Command != "pwd" || rec.spawns[0].WorkingDirectory != "" {
		t.Fatalf("spawns = %+v", rec.spawns)
	}
}

func TestBashToolUsesExecutionSandbox(t *testing.T) {
	ctx := context.Background()
	firstSandbox, firstRoot := newSandbox(t)
	secondSandbox, secondRoot := newSandbox(t)
	first := &recordingSandbox{SandboxSession: firstSandbox, description: "first sandbox", mount: firstRoot}
	second := &recordingSandbox{SandboxSession: secondSandbox, description: "second sandbox", mount: secondRoot}
	tool, err := CreateBashTool(ctx, Options{WorkingDirectory: "/isolated"})
	if err != nil {
		t.Fatal(err)
	}
	for _, sandbox := range []*recordingSandbox{first, second} {
		if len(sandbox.runs)+len(sandbox.spawns) != 0 {
			t.Fatalf("%s accessed before execution", sandbox.description)
		}
		description := tool.DescriptionFunc(ctx, types.ToolDescriptionOptions{ExperimentalSandbox: sandbox})
		if !strings.HasSuffix(description, "\n"+sandbox.description) {
			t.Fatalf("description = %q", description)
		}
	}
	if got := execBash(t, tool, first, "echo first > marker"); got != (Output{}) {
		t.Fatalf("write in first sandbox: %+v", got)
	}
	if got := execBash(t, tool, second, "test ! -e marker && echo second > marker"); got != (Output{}) {
		t.Fatalf("write in second sandbox: %+v", got)
	}
	for _, tc := range []struct {
		sandbox *recordingSandbox
		want    string
	}{{first, "first\n"}, {second, "second\n"}} {
		if got := execBash(t, tool, tc.sandbox, "cat marker"); got != (Output{Stdout: tc.want}) {
			t.Fatalf("read in %s: %+v", tc.sandbox.description, got)
		}
		if len(tc.sandbox.runs) != 2 || len(tc.sandbox.spawns) != 2 || tc.sandbox.spawns[1].WorkingDirectory != "/isolated" {
			t.Fatalf("%s setup/command calls = %v / %v", tc.sandbox.description, tc.sandbox.runs, tc.sandbox.spawns)
		}
	}
}

func TestBashToolRequiresSandbox(t *testing.T) {
	tool, err := CreateBashTool(context.Background(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, sandbox := range []any{nil, struct{}{}, (*local.Session)(nil)} {
		_, err := tool.Execute(context.Background(), map[string]interface{}{"command": "true"}, types.ToolExecutionOptions{ExperimentalSandbox: sandbox})
		var invalid *providerrors.InvalidArgumentError
		if !errors.As(err, &invalid) || invalid.Field != "ExperimentalSandbox" || !strings.Contains(err.Error(), "Pass ExperimentalSandbox") {
			t.Fatalf("sandbox %T: err = %v", sandbox, err)
		}
	}
	if got := tool.DescriptionFunc(context.Background(), types.ToolDescriptionOptions{ExperimentalSandbox: (*recordingSandbox)(nil)}); got != tool.Description {
		t.Fatalf("description with a typed nil sandbox = %q, want %q", got, tool.Description)
	}
}

func TestBashToolWorkingDirectory(t *testing.T) {
	for _, suffix := range []string{"custom/work/", "it's $(echo literal)", ""} {
		name := "root"
		if suffix != "" {
			name = suffix
		}
		// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > initializes and executes in a custom working directory: %s
		//
		// Go idiom: the sandbox is a real directory tree rooted in a temp dir,
		// so the two non-root parameters run under it (base + "/" + the TS
		// value). The "/" parameter checks the description only: writing
		// "/input.txt" would write to the host root, so its write and cat
		// assertions are not made.
		t.Run(name, func(t *testing.T) {
			sb, base := newSandbox(t)
			dir := "/"
			if suffix != "" {
				dir = base + "/" + suffix
			}
			tool, err := CreateBashTool(context.Background(), Options{WorkingDirectory: dir})
			if err != nil {
				t.Fatal(err)
			}
			description := tool.DescriptionFunc(context.Background(), types.ToolDescriptionOptions{ExperimentalSandbox: sb})
			if !strings.Contains(description, "Every command starts in "+normalizePosix(dir)+". ") {
				t.Fatalf("description = %q", description)
			}
			if suffix == "" {
				return
			}
			if got := execBash(t, tool, sb, "test -d ."); got != (Output{}) {
				t.Fatalf("working directory setup: %+v", got)
			}
			if err := sb.WriteTextFile(context.Background(), providerutils.SandboxWriteTextFileOptions{Path: dir + "/input.txt", Content: "hello"}); err != nil {
				t.Fatal(err)
			}
			if got := execBash(t, tool, sb, "cat input.txt"); got != (Output{Stdout: "hello"}) {
				t.Fatalf("cat = %+v", got)
			}
		})
	}
}

// Go idiom for the three cases below: CreateBashTool takes no sandbox, so it
// cannot change a session; the recording sandbox only proves nothing ran.
// Option values that Go's int cannot hold (1.5, NaN, Infinity) are not
// constructible, so those TS parameters are not made.
func TestBashToolRejectsInvalidOptionsBeforeChangingTheSession(t *testing.T) {
	sb, _ := newSandbox(t)
	rec := &recordingSandbox{SandboxSession: sb}
	check := func(t *testing.T, name string, opts Options, field string) {
		t.Helper()
		_, err := CreateBashTool(context.Background(), opts)
		var invalid *providerrors.InvalidArgumentError
		if !errors.As(err, &invalid) || invalid.Field != field {
			t.Fatalf("%s: err = %v, want InvalidArgumentError for %s", name, err, field)
		}
		if len(rec.runs)+len(rec.spawns) != 0 {
			t.Fatalf("%s: the session was changed", name)
		}
	}
	// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > rejects relative working directories before changing the session
	t.Run("relative working directory", func(t *testing.T) {
		check(t, "relative working directory", Options{WorkingDirectory: "relative"}, "workingDirectory")
	})
	timeouts, lengths := []int{0, -1}, []int{0, -1}
	// Values past the TS bounds exist only where int is 64 bits; this test
	// also builds for linux/386 and linux/arm.
	if math.MaxInt > MaxTimeoutMs {
		tooLong, unsafe := int64(MaxTimeoutMs)+1, maxSafeInteger+1
		timeouts = append(timeouts, int(tooLong))
		lengths = append(lengths, int(unsafe))
		safe := maxSafeInteger
		if _, err := CreateBashTool(context.Background(), Options{MaxOutputLength: intPtr(int(safe))}); err != nil {
			t.Fatalf("MAX_SAFE_INTEGER maxOutputLength rejected: %v", err)
		}
	}
	// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > rejects an invalid timeout before changing the session: %s
	t.Run("invalid timeouts", func(t *testing.T) {
		for _, v := range timeouts {
			check(t, "timeout "+strconv.Itoa(v), Options{WorkingDirectory: "/app", TimeoutMs: intPtr(v)}, "timeout")
		}
	})
	// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > rejects an invalid output limit: %s
	t.Run("invalid output limits", func(t *testing.T) {
		for _, v := range lengths {
			check(t, "maxOutputLength "+strconv.Itoa(v), Options{MaxOutputLength: intPtr(v)}, "maxOutputLength")
		}
	})
	if _, err := CreateBashTool(context.Background(), Options{TimeoutMs: intPtr(2_147_483_647)}); err != nil {
		t.Fatalf("max timeout rejected: %v", err)
	}
}

// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > fails initialization when the working directory cannot be created
//
// Go idiom: the directory is created at execution (CreateBashTool takes no
// sandbox), so the failure is Execute's error, not the constructor's.
func TestBashToolFailsWhenWorkingDirectoryCannotBeCreated(t *testing.T) {
	sb, _ := newSandbox(t)
	rec := &recordingSandbox{SandboxSession: sb, runFn: func(providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
		return providerutils.SandboxRunResult{ExitCode: 1, Stderr: "Permission denied"}, nil
	}}
	tool, err := CreateBashTool(context.Background(), Options{WorkingDirectory: "/app"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = tool.Execute(context.Background(), map[string]interface{}{"command": "true"}, types.ToolExecutionOptions{ExperimentalSandbox: rec})
	if len(rec.runs) != 1 || len(rec.spawns) != 0 || rec.writes != 0 {
		t.Fatalf("setup/command/write calls = %v / %v / %d", rec.runs, rec.spawns, rec.writes)
	}
	if err == nil || !strings.Contains(err.Error(), "Failed to create working directory: Permission denied") {
		t.Fatalf("err = %v", err)
	}
}

func TestBashToolSharesFilesAndResetsShellState(t *testing.T) {
	sb, _ := newSandbox(t)
	if err := sb.WriteTextFile(context.Background(), providerutils.SandboxWriteTextFileOptions{Path: "data/words.txt", Content: "pear\napple\npear\n"}); err != nil {
		t.Fatal(err)
	}
	first, _ := CreateBashTool(context.Background(), Options{})
	second, _ := CreateBashTool(context.Background(), Options{})

	if got := execBash(t, first, sb, "cat data/words.txt | sort | uniq > report.txt"); got != (Output{}) {
		t.Fatalf("pipeline = %+v", got)
	}
	if got := execBash(t, second, sb, "cat report.txt"); got != (Output{Stdout: "apple\npear\n"}) {
		t.Fatalf("second tool sees %+v", got)
	}
	// Shell state does not persist between calls; files do.
	execBash(t, first, sb, "mkdir subdir; cd subdir; export NAME=value; touch saved")
	got := execBash(t, first, sb, `printf "name=%s\n" "$NAME"; test -f subdir/saved`)
	if got != (Output{Stdout: "name=\n"}) {
		t.Fatalf("state = %+v", got)
	}
}

// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > preserves stderr and nonzero exit codes for model recovery
func TestBashToolPreservesStderrAndExitCode(t *testing.T) {
	sb, _ := newSandbox(t)
	tool, _ := CreateBashTool(context.Background(), Options{})
	got := execBash(t, tool, sb, "echo partial; echo failure >&2; exit 7")
	if got != (Output{Stdout: "partial\n", Stderr: "failure\n", ExitCode: 7}) {
		t.Fatalf("got %+v", got)
	}
}

func TestBashToolOutputLimit(t *testing.T) {
	sb, _ := newSandbox(t)
	small, _ := CreateBashTool(context.Background(), Options{MaxOutputLength: intPtr(4)})
	// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > applies the configured output limit to both streams
	t.Run("configured limit applies to both streams", func(t *testing.T) {
		if got := execBash(t, small, sb, "printf 123456789; printf abcdefghi >&2"); got != (Output{
			Stdout: "1234\n[Output truncated: 5 characters omitted.]",
			Stderr: "abcd\n[Output truncated: 5 characters omitted.]",
		}) {
			t.Fatalf("got %+v", got)
		}
	})
	// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > leaves output at the limit unchanged
	t.Run("output at the limit is unchanged", func(t *testing.T) {
		if got := execBash(t, small, sb, "printf 1234"); got != (Output{Stdout: "1234"}) {
			t.Fatalf("at the limit: %+v", got)
		}
	})
	t.Run("multibyte output is cut on characters (Go-only)", func(t *testing.T) {
		if got := execBash(t, small, sb, "printf 'héllo wörld'"); got.Stdout != "héll\n[Output truncated: 7 characters omitted.]" {
			t.Fatalf("multibyte: %+v", got)
		}
	})

	// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > uses the default output limit
	t.Run("default output limit", func(t *testing.T) {
		def, _ := CreateBashTool(context.Background(), Options{})
		if err := sb.WriteTextFile(context.Background(), providerutils.SandboxWriteTextFileOptions{Path: "large.txt", Content: strings.Repeat("x", 30_001)}); err != nil {
			t.Fatal(err)
		}
		want := Output{Stdout: strings.Repeat("x", 30_000) + "\n[Output truncated: 1 characters omitted.]"}
		if got := execBash(t, def, sb, "cat large.txt"); got != want {
			t.Fatalf("default limit: stdout len=%d stderr=%q exit=%d", len(got.Stdout), got.Stderr, got.ExitCode)
		}
	})
}

// Output is bounded while it streams, not after it has been buffered.
func TestBashToolDiscardsOutputBeyondTheLimitWhileStreaming(t *testing.T) {
	sb, _ := newSandbox(t)
	tool, _ := CreateBashTool(context.Background(), Options{MaxOutputLength: intPtr(100)})
	got := execBash(t, tool, sb, "head -c 50000000 /dev/zero | tr '\\0' y")
	if want := strings.Repeat("y", 100) + "\n[Output truncated: 49999900 characters omitted.]"; got.Stdout != want {
		t.Fatalf("stdout = %.60q... (len %d)", got.Stdout, len(got.Stdout))
	}
}

func TestBashToolTimeout(t *testing.T) {
	for _, withCallerContext := range []bool{false, true} {
		t.Run("caller context "+strconv.FormatBool(withCallerContext), func(t *testing.T) {
			sb, workDir := newSandbox(t)
			// 1 s leaves a loaded machine time to start the shell and print
			// "before" before the timeout; the command would run 20 s.
			tool, err := CreateBashTool(context.Background(), Options{TimeoutMs: intPtr(1000)})
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			if withCallerContext {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				defer cancel()
			}
			start := time.Now()
			out, err := tool.Execute(ctx, map[string]interface{}{"command": "echo before; sleep 20; echo finished > marker.txt"}, types.ToolExecutionOptions{ExperimentalSandbox: sb})
			if err != nil {
				t.Fatal(err)
			}
			if got := out.(Output); got.ExitCode != TimeoutExitCode || got.Stdout != "before\n" {
				t.Fatalf("got %+v", got)
			}
			if time.Since(start) > 15*time.Second {
				t.Fatal("the timeout did not stop the command")
			}
			if _, err := os.Stat(filepath.Join(workDir, "marker.txt")); !os.IsNotExist(err) {
				t.Fatalf("marker.txt exists after the command was stopped (stat err %v)", err)
			}
			if ctx.Err() != nil {
				t.Fatal("the caller's context was cancelled by the tool")
			}
			// Each execution gets a fresh timeout, even after one expired.
			if got := execBash(t, tool, sb, "echo hello"); got != (Output{Stdout: "hello\n"}) {
				t.Fatalf("after timeout: %+v", got)
			}
		})
	}
}

// The timeout kills the whole process group, not just the shell.
//
// The background child is a proctest waiter (it names workDir in its argv and
// exits on workDir/release): the test only observes whether it is gone and
// never signals it; a survivor is reported and released (kill-audit-2 Q4).
func TestBashToolTimeoutKillsTheWholeProcessGroup(t *testing.T) {
	sb, workDir := newSandbox(t)
	proctest.Cleanup(t, workDir)
	tool, _ := CreateBashTool(context.Background(), Options{TimeoutMs: intPtr(300)})
	out := execBash(t, tool, sb, proctest.Waiter(workDir)+" & echo $! > gc.pid; wait")
	if out.ExitCode != TimeoutExitCode {
		t.Fatalf("got %+v", out)
	}
	pid := proctest.ReadPIDNow(workDir, "gc.pid")
	if pid <= 0 {
		t.Fatal("the command did not record its child's pid")
	}
	deadline := time.Now().Add(3 * time.Second)
	for proctest.RunningIn(pid, workDir) {
		if time.Now().After(deadline) {
			t.Errorf("child process %d survived the timeout (left to the release, not killed)", pid)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestBashToolPropagatesCallerCancellation(t *testing.T) {
	sb, _ := newSandbox(t)
	for _, timeoutMs := range []*int{nil, intPtr(10_000)} {
		tool, _ := CreateBashTool(context.Background(), Options{TimeoutMs: timeoutMs})

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := tool.Execute(ctx, map[string]interface{}{"command": "echo hello"}, types.ToolExecutionOptions{ExperimentalSandbox: sb}); !errors.Is(err, context.Canceled) {
			t.Fatalf("already cancelled: err = %v", err)
		}

		ctx, cancel = context.WithCancel(context.Background())
		time.AfterFunc(100*time.Millisecond, cancel)
		start := time.Now()
		_, err := tool.Execute(ctx, map[string]interface{}{"command": "sleep 5"}, types.ToolExecutionOptions{ExperimentalSandbox: sb})
		if !errors.Is(err, context.Canceled) || time.Since(start) > 4*time.Second {
			t.Fatalf("cancelled mid-command: err = %v after %v", err, time.Since(start))
		}
	}
}

func TestBashToolRejectsNonStringCommand(t *testing.T) {
	sb, _ := newSandbox(t)
	tool, _ := CreateBashTool(context.Background(), Options{})
	if _, err := tool.Execute(context.Background(), map[string]interface{}{"command": 5}, types.ToolExecutionOptions{ExperimentalSandbox: sb}); err == nil {
		t.Fatal("expected an error")
	}
}

// The byte budget is maxChars*utf8.UTFMax and must not overflow int on any
// architecture.
func TestBoundedOutputByteBudget(t *testing.T) {
	if got := newBoundedOutput(30_000).maxBytes; got != 30_000*utf8.UTFMax {
		t.Fatalf("maxBytes = %d", got)
	}
	if got := newBoundedOutput(int(maxScaledChars)).maxBytes; got != int(maxScaledChars)*utf8.UTFMax || got <= 0 {
		t.Fatalf("maxBytes at the scaling limit = %d", got)
	}
	if got := newBoundedOutput(math.MaxInt).maxBytes; got != math.MaxInt {
		t.Fatalf("maxBytes for math.MaxInt = %d", got)
	}
}

// The character counter must not wrap past 2^31-1 where int is 32 bits, or
// the truncation notice is lost. Seed it near the limit instead of streaming
// gigabytes.
func TestBoundedOutputTotalPastMaxInt32(t *testing.T) {
	o := newBoundedOutput(3)
	o.total = math.MaxInt32 - 1
	if _, err := o.Write([]byte("abcd")); err != nil {
		t.Fatal(err)
	}
	want := "abc\n[Output truncated: 2147483647 characters omitted.]"
	if got := o.String(); got != want {
		t.Fatalf("String() = %q, want %q", got, want)
	}
}
