//go:build !windows

package local

// More ports of the sandbox-just-bash cases (scope.go maps that package to
// this one). Go idiom as in ts_just_bash_session_test.go: the TS `/work`
// directory is the session work directory, a TS abort signal is a cancelled
// context, TS throws are returned errors. just-bash is an in-memory JS shell:
// the local sandbox runs the host's real bash and realpath, so the cases that
// seed or preserve a JS `realpath` command have no Go counterpart.

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > description > mentions the current working directory
func TestTSJBDescriptionMentionsTheWorkingDirectory(t *testing.T) {
	s, wd := tsJBSession(t)
	for name, session := range map[string]providerutils.SandboxSession{"session": s, "restricted": s.Restricted()} {
		if got := session.Description(); !strings.Contains(got, "Current working directory: "+wd) {
			t.Errorf("%s description = %q, want it to contain %q", name, got, "Current working directory: "+wd)
		}
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-legacy-sandbox-provider.test.ts :: JustBashSandboxProvider > seeds realpath and resolves chained symlinks
//
// Go idiom: nothing is seeded; the host realpath resolves the chain.
func TestTSJBRealpathResolvesChainedSymlinks(t *testing.T) {
	s, wd := tsJBSession(t)
	res := tsJBRun(t, s, providerutils.SandboxProcessOptions{Command: strings.Join([]string{
		"mkdir -p target/docs",
		"printf 'content\\n' > target/docs/read.txt",
		"ln -s target intermediate",
		"ln -s intermediate/docs linked-docs",
	}, " && ")})
	if res.ExitCode != 0 {
		t.Fatalf("setup = %+v", res)
	}
	got := tsJBRun(t, s, providerutils.SandboxProcessOptions{Command: "realpath " + wd + "/linked-docs/read.txt"})
	if got.ExitCode != 0 || got.Stdout != wd+"/target/docs/read.txt\n" {
		t.Fatalf("realpath = %+v, want %q", got, wd+"/target/docs/read.txt\n")
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-legacy-sandbox-provider.test.ts :: JustBashSandboxProvider > preserves trailing newlines in symlink targets
func TestTSJBRealpathPreservesTrailingNewlinesInSymlinkTargets(t *testing.T) {
	s, wd := tsJBSession(t)
	target := wd + "/target\nfile"
	tsJBWrite(t, s, target, "content\n")
	setup := tsJBRun(t, s, providerutils.SandboxProcessOptions{Command: "ln -s " + shellQuote("target\nfile") + " " + shellQuote(wd+"/link")})
	if setup.ExitCode != 0 {
		t.Fatalf("ln = %+v", setup)
	}
	got := tsJBRun(t, s, providerutils.SandboxProcessOptions{Command: "realpath " + wd + "/link"})
	if got.ExitCode != 0 || got.Stdout != target+"\n" {
		t.Fatalf("realpath = %+v, want %q", got, target+"\n")
	}
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// TS: packages/sandbox-just-bash/src/just-bash-network-sandbox-session.test.ts :: JustBashNetworkSandboxSession > delegates destroy to stop
//
// Go idiom: Stop cannot be spied on, so the delegation is read from its
// effect: a destroyed session is stopped (it refuses to start a process) and
// its directory is gone.
func TestTSJBDestroyDelegatesToStop(t *testing.T) {
	s, wd := tsJBSession(t)
	if err := s.Destroy(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, err := s.Spawn(context.Background(), providerutils.SandboxProcessOptions{Command: "echo hi"})
	if err == nil || !strings.Contains(err.Error(), "session is stopped") {
		t.Fatalf("Spawn after Destroy: err = %v, want the stopped-session error", err)
	}
	if _, err := os.Stat(wd); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the work directory survives Destroy (stat err %v)", err)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox.test.ts :: new just-bash sandbox sessions > prepares every new sandbox after installing realpath
//
// Go idiom: the prepare hook is CreateSandboxSessionOptions.OnFirstCreate,
// which runs once for each new session; the TS template identity has no Go
// counterpart here.
func TestTSJBPreparesEveryNewSandbox(t *testing.T) {
	ctx := context.Background()
	p := newTestProvider(t)
	prepared := 0
	opts := harness.CreateSandboxSessionOptions{OnFirstCreate: func(ctx context.Context, session providerutils.SandboxSession) error {
		prepared++
		res, err := session.Run(ctx, providerutils.SandboxProcessOptions{Command: "realpath /tmp"})
		if err != nil || res.ExitCode != 0 {
			t.Errorf("realpath in the prepare hook = %+v, %v", res, err)
		}
		return nil
	}}
	first, err := p.CreateSession(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Destroy(ctx) //nolint:errcheck
	second, err := p.CreateSession(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Destroy(ctx) //nolint:errcheck
	if prepared != 2 {
		t.Fatalf("prepare ran %d times, want 2", prepared)
	}
}

// CI only: this case stops a process group (Kill), which the local runs of
// this job do not exercise.
//
// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > spawn > kill() terminates the process
func TestTSJBSpawnKillTerminatesTheProcess(t *testing.T) {
	s, _ := tsJBSession(t)
	proc, err := s.Spawn(context.Background(), providerutils.SandboxProcessOptions{Command: "sleep 10"})
	if err != nil {
		t.Fatal(err)
	}
	if err := proc.Kill(); err != nil {
		t.Fatal(err)
	}
	res, err := tsJBWaitWithin(t, proc, 5*time.Second)
	if err != nil {
		t.Fatalf("Wait after Kill: %v", err)
	}
	if res.ExitCode == 0 {
		t.Fatal("a killed process exited 0")
	}
}

// CI only: the cancelled context stops a process group.
//
// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > spawn > abortSignal aborts a running process
func TestTSJBSpawnAbortSignalAbortsARunningProcess(t *testing.T) {
	s, _ := tsJBSession(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	proc, err := s.Spawn(ctx, providerutils.SandboxProcessOptions{Command: "sleep 10"})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	_, err = tsJBWaitWithin(t, proc, 5*time.Second)
	if err == nil {
		t.Fatal("Wait after the context was cancelled returned no error")
	}
}

// tsJBWaitWithin is proc.Wait with a watchdog.
func tsJBWaitWithin(t *testing.T, proc providerutils.SandboxProcess, d time.Duration) (providerutils.SandboxProcessResult, error) {
	t.Helper()
	type waited struct {
		res providerutils.SandboxProcessResult
		err error
	}
	c := make(chan waited, 1)
	go func() { r, err := proc.Wait(); c <- waited{r, err} }()
	select {
	case w := <-c:
		return w.res, w.err
	case <-time.After(d):
		t.Fatalf("Wait did not return within %v", d)
		return providerutils.SandboxProcessResult{}, nil
	}
}
