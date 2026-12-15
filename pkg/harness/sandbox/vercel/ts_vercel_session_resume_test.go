package vercel

// Lazy resume of a stopped sandbox (vercel-sandbox-session.test.ts "resumes a
// stopped sandbox before resolving a relative workingDirectory", and the same
// behaviour of every other session method, which TS gets from the native
// Sandbox resuming itself when a command runs). The fake server answers 410
// sandbox_stopped on command and file endpoints of a stopped session, and a
// GET ...?resume=true starts a new session with a new id and cwd, so a
// request that still carries the old session id fails with 404.

import (
	"context"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

const (
	resumeNewSession = "sess_resumed"
	resumeNewCWD     = "/vercel/sandbox"
)

// resumeFixture builds a stopped sandbox. How it got stopped is the variant:
// "stopped by the caller" (Sandbox.Stop: the handle knows its status) or
// "stopped behind the handle's back" (session timeout: the handle still
// believes it is running and learns from the 410).
func resumeFixture(t *testing.T, variant string) (*fakeServer, *Sandbox, *[]string) {
	t.Helper()
	f := newFakeServer()
	t.Cleanup(f.Close)
	f.rejectStopped = true
	var mu sync.Mutex
	var sessions []string // session id of each bash command the server ran
	f.CommandFn = func(sessionID, _ string, _ []string, _ string, _ map[string]string) CommandScript {
		mu.Lock()
		defer mu.Unlock()
		sessions = append(sessions, sessionID)
		return CommandScript{Stdout: "out"}
	}
	sbx := newTestSandbox(t, f, "sbx_resume_"+variant)
	state := f.byName["sbx_resume_"+variant]
	state.resumedSessionID = resumeNewSession
	state.resumedCWD = resumeNewCWD
	state.files = map[string][]byte{"vercel/sandbox/a.bin": []byte("hello")}
	switch variant {
	case "stopped by the caller":
		if _, err := sbx.Stop(context.Background()); err != nil {
			t.Fatal(err)
		}
	case "stopped behind the handle's back":
		state.stopped = true
	}
	return f, sbx, &sessions
}

func TestTSVercelSessionLazyResume(t *testing.T) {
	for _, variant := range []string{"stopped by the caller", "stopped behind the handle's back"} {
		t.Run(variant, func(t *testing.T) {
			// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > run > resumes a stopped sandbox before resolving a relative workingDirectory
			t.Run("run resumes before resolving a relative workingDirectory", func(t *testing.T) {
				f, sbx, _ := resumeFixture(t, variant)
				var cwd string
				inner := f.CommandFn
				f.CommandFn = func(id, c string, a []string, wd string, e map[string]string) CommandScript {
					cwd = wd
					return inner(id, c, a, wd, e)
				}
				if _, err := NewSession(sbx).Run(context.Background(), providerutils.SandboxProcessOptions{Command: "ls", WorkingDirectory: "project"}); err != nil {
					t.Fatalf("Run on a stopped sandbox: %v", err)
				}
				if cwd != "/vercel/sandbox/project" {
					t.Fatalf("cwd = %q, want /vercel/sandbox/project", cwd)
				}
			})
			// The class check: every other session method resumes too.
			ctx := context.Background()
			ops := []struct {
				name string
				do   func(s *Session) error
			}{
				{"run", func(s *Session) error {
					_, err := s.Run(ctx, providerutils.SandboxProcessOptions{Command: "echo"})
					return err
				}},
				{"bounded run", func(s *Session) error {
					_, err := s.Run(ctx, providerutils.SandboxProcessOptions{Command: "echo", MaxOutputLength: 10})
					return err
				}},
				{"spawn", func(s *Session) error {
					p, err := s.Spawn(ctx, providerutils.SandboxProcessOptions{Command: "echo"})
					if err != nil {
						return err
					}
					_, err = p.Wait()
					return err
				}},
				{"readBinaryFile", func(s *Session) error {
					b, err := s.ReadBinaryFile(ctx, "/vercel/sandbox/a.bin")
					if err == nil && string(b) != "hello" {
						t.Errorf("content = %q, want hello", b)
					}
					return err
				}},
				{"writeBinaryFile", func(s *Session) error {
					return s.WriteBinaryFile(ctx, "/vercel/sandbox/b.bin", []byte{1})
				}},
				{"writeBinaryFile with a relative path", func(s *Session) error {
					return s.WriteBinaryFile(ctx, "c.bin", []byte{1})
				}},
				{"stat", func(s *Session) error { _, err := s.Stat(ctx, "/x"); return err }},
				{"listDirectory", func(s *Session) error { _, err := s.ListDirectory(ctx, "/x"); return err }},
				{"deleteFile", func(s *Session) error { _, err := s.DeleteFile(ctx, "/x"); return err }},
			}
			for _, op := range ops {
				t.Run(op.name, func(t *testing.T) {
					f, sbx, sessions := resumeFixture(t, variant)
					err := op.do(NewSession(sbx))
					// Stat, listDirectory and deleteFile parse a script
					// result the fake does not produce: only a stale-session
					// or stopped-sandbox failure is what this test is about.
					if err != nil && isSandboxStoppedOrStopping(err) {
						t.Fatalf("%s on a stopped sandbox failed: %v", op.name, err)
					}
					if apiErr, ok := err.(*APIError); ok {
						t.Fatalf("%s: API error %v", op.name, apiErr)
					}
					for _, id := range *sessions {
						if id != resumeNewSession {
							t.Fatalf("a command ran on session %q, want %q", id, resumeNewSession)
						}
					}
					f.mu.Lock()
					gets := len(f.getRequests)
					f.mu.Unlock()
					if gets != 1 || f.getRequests[0].Resume != "true" {
						t.Fatalf("resume requests = %+v, want exactly one with resume=true", f.getRequests)
					}
					if sbx.CWD() != resumeNewCWD {
						t.Fatalf("cwd after resume = %q", sbx.CWD())
					}
				})
			}
		})
	}
}
