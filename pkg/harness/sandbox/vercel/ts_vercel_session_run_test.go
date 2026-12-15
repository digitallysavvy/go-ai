package vercel

// Ports of run / spawn cases of vercel-sandbox-session.test.ts that need
// inputs the existing session tests do not use. TS mocks the native Sandbox;
// Go runs against the fake HTTP server (testserver_test.go) or the recording
// wire server (r87_tools_test.go). Idiom: AbortSignal.reason is the
// context.Cause of the context, and `writer.write` is Stdin().Write.

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

func tsRunCWD(t *testing.T, sessionCWD, workingDirectory string) string {
	t.Helper()
	f := newFakeServer()
	defer f.Close()
	var cwds []string
	f.CommandFn = func(_, _ string, _ []string, cwd string, _ map[string]string) CommandScript {
		cwds = append(cwds, cwd)
		return CommandScript{}
	}
	sbx := newTestSandbox(t, f, "sbx_cwd_ts")
	if sessionCWD != "" {
		sbx.cwd = sessionCWD // TS currentSession: () => ({ cwd })
	}
	if _, err := NewSession(sbx).Run(context.Background(), providerutils.SandboxProcessOptions{Command: "ls", WorkingDirectory: workingDirectory}); err != nil {
		t.Fatal(err)
	}
	if len(cwds) != 1 {
		t.Fatalf("commands = %d, want 1", len(cwds))
	}
	return cwds[0]
}

func TestTSVercelSessionRunAndSpawn(t *testing.T) {
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > run > resolves a relative workingDirectory against the session cwd
	t.Run("run resolves a relative workingDirectory against the session cwd", func(t *testing.T) {
		// The fake server's session cwd is /vercel/sandbox, as in the TS mock.
		if got := tsRunCWD(t, "", "project/src"); got != "/vercel/sandbox/project/src" {
			t.Fatalf("cwd = %q, want /vercel/sandbox/project/src", got)
		}
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > run > does not normalize a relative workingDirectory
	t.Run("run does not normalize a relative workingDirectory", func(t *testing.T) {
		if got := tsRunCWD(t, "/", "link/.."); got != "/link/.." {
			t.Fatalf("cwd = %q, want /link/..", got)
		}
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > run > throws on pre-aborted signal
	t.Run("run throws on pre-aborted signal", func(t *testing.T) {
		f := newFakeServer()
		defer f.Close()
		var ran atomic.Int32
		f.CommandFn = func(_, _ string, _ []string, _ string, _ map[string]string) CommandScript {
			ran.Add(1)
			return CommandScript{}
		}
		sess := NewSession(newTestSandbox(t, f, "sbx_preabort"))
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := sess.Run(ctx, providerutils.SandboxProcessOptions{Command: "echo"}); err == nil {
			t.Fatal("Run with a cancelled context returned nil")
		}
		if ran.Load() != 0 {
			t.Fatalf("commands run = %d, want 0", ran.Load())
		}
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > does not start a command when the signal is already aborted
	t.Run("spawn does not start a command when the signal is already aborted", func(t *testing.T) {
		sb, reqs, mu := r87toolsStdinServer(t, func(int, string) (int, string) { return 200, `{}` })
		cause := errors.New("already cancelled")
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(cause)
		_, err := NewSession(sb).Spawn(ctx, providerutils.SandboxProcessOptions{Command: "cat", Stdin: true})
		if err != cause { //nolint:errorlint // TS rejects with the reason itself
			t.Fatalf("Spawn err = %v, want the abort cause", err)
		}
		mu.Lock()
		defer mu.Unlock()
		for _, r := range *reqs {
			if strings.HasSuffix(r.path, "/cmd") {
				t.Fatalf("a command was started: %+v", r)
			}
		}
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > pre-aborted signal causes wait() to reject
	t.Run("spawn abort with a reason makes wait() reject with it", func(t *testing.T) {
		// TS spawns first and aborts afterwards (the title says pre-aborted).
		f := newFakeServer()
		defer f.Close()
		f.blockLogs = true
		f.logsStarted = make(chan struct{})
		f.logsEnded = make(chan struct{}, 4)
		f.CommandFn = func(_, _ string, _ []string, _ string, _ map[string]string) CommandScript {
			return CommandScript{Stdout: "x"}
		}
		ctx, cancel := context.WithCancelCause(context.Background())
		defer cancel(nil)
		p, err := NewSession(newTestSandbox(t, f, "sbx_waitabort")).Spawn(ctx, providerutils.SandboxProcessOptions{Command: "sleep 10"})
		if err != nil {
			t.Fatal(err)
		}
		cancel(errors.New("user cancelled"))
		if _, err := p.Wait(); err == nil || !strings.Contains(err.Error(), "user cancelled") {
			t.Fatalf("Wait err = %v, want it to carry %q", err, "user cancelled")
		}
	})
	for _, tc := range []struct {
		name  string
		stdin bool
	}{
		// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > omits stdin when the option is %s
		{"omits stdin when the option is unset", false},
		// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > omits stdin when the option is %s
		{"omits stdin when the option is false", false},
	} {
		t.Run("spawn "+tc.name, func(t *testing.T) {
			// Go has no undefined/false distinction: both rows are Stdin == false.
			sb, reqs, mu := r87toolsStdinServer(t, func(int, string) (int, string) { return 200, `{}` })
			p, err := NewSession(sb).Spawn(context.Background(), providerutils.SandboxProcessOptions{Command: "echo hello", Stdin: tc.stdin})
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := p.(providerutils.WritableSandboxProcess); ok {
				t.Fatalf("process %T has stdin", p)
			}
			res, err := p.Wait()
			if err != nil || res.ExitCode != 0 {
				t.Fatalf("Wait = %+v, %v; want exit 0", res, err)
			}
			mu.Lock()
			defer mu.Unlock()
			for _, r := range *reqs {
				if strings.HasSuffix(r.path, "/cmd") && strings.Contains(r.body, "attachStdin") {
					t.Fatalf("cmd body %s carries attachStdin", r.body)
				}
				if strings.HasSuffix(r.path, "/stdin") {
					t.Fatalf("stdin request sent: %+v", r)
				}
			}
		})
	}
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > propagates write failures without retrying or sending queued writes
	t.Run("spawn propagates write failures without retrying or sending queued writes", func(t *testing.T) {
		sb, reqs, mu := r87toolsStdinServer(t, func(n int, _ string) (int, string) {
			if n == 1 { // the offset probe
				return 200, `{"command":{"id":"c1"},"bytesWritten":0}`
			}
			return 400, `{"error":{"message":"write failed","code":"command_stdin_unavailable"}}`
		})
		p, err := NewSession(sb).Spawn(context.Background(), providerutils.SandboxProcessOptions{Command: "cat", Stdin: true})
		if err != nil {
			t.Fatal(err)
		}
		in := p.(providerutils.WritableSandboxProcess).Stdin()
		_, first := in.Write([]byte{1})
		_, second := in.Write([]byte{2})
		var apiErr *APIError
		if !errors.As(first, &apiErr) || apiErr.Code != "command_stdin_unavailable" || second != first {
			t.Fatalf("write errors = %v, %v; want the same API error twice", first, second)
		}
		mu.Lock()
		defer mu.Unlock()
		bodies := r87toolsStdinBodies(*reqs)
		// TS writeStdin once. Go sends the offset probe first, then the one
		// data write: no retry, no second data write, no close.
		if len(bodies) != 2 || strings.Contains(strings.Join(bodies, ""), "close") {
			t.Fatalf("stdin requests = %q, want the probe and one write, no close", bodies)
		}
		for _, r := range *reqs {
			if strings.HasSuffix(r.path, "/kill") {
				t.Fatal("the command was killed")
			}
		}
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > propagates close failures
	t.Run("spawn propagates close failures", func(t *testing.T) {
		sb, reqs, mu := r87toolsStdinServer(t, func(_ int, body string) (int, string) {
			if strings.Contains(body, `"close":true`) {
				return 400, `{"error":{"message":"close failed","code":"command_stdin_unavailable"}}`
			}
			return 200, `{"command":{"id":"c1"},"bytesWritten":0}`
		})
		p, err := NewSession(sb).Spawn(context.Background(), providerutils.SandboxProcessOptions{Command: "cat", Stdin: true})
		if err != nil {
			t.Fatal(err)
		}
		err = p.(providerutils.WritableSandboxProcess).Stdin().Close()
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Code != "command_stdin_unavailable" {
			t.Fatalf("Close err = %v, want the API error", err)
		}
		mu.Lock()
		defer mu.Unlock()
		closes := 0
		for _, b := range r87toolsStdinBodies(*reqs) {
			if strings.Contains(b, `"close":true`) {
				closes++
			}
		}
		if closes != 1 {
			t.Fatalf("close requests = %d, want exactly 1", closes)
		}
		for _, r := range *reqs {
			if strings.HasSuffix(r.path, "/kill") {
				t.Fatal("the command was killed")
			}
		}
	})
}
