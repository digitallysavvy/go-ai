package vercel

// Ports of the remaining stdin / abort cases of
// packages/sandbox-vercel/src/vercel-sandbox-session.test.ts (spawn), on the
// stdinWire fake of ts_vercel_session_stdin_test.go. Go idiom: the process
// stdin is an io.WriteCloser and the abort signal is the spawn context, so
// WritableStream.abort(reason), writer.closed, the writer lock and
// addEventListener/removeEventListener spies have no Go form. Each case below
// says which of its TS assertions are therefore not made.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

func TestTSVercelSessionSpawnStdinAbort(t *testing.T) {
	bg := context.Background()

	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > aborting stdin sends EOF without killing or waiting for the process
	t.Run("aborting stdin sends EOF without killing or waiting for the process", func(t *testing.T) {
		// Go has no writer.abort(reason); Close() is the nearest explicit
		// stdin end. Not made: the reason arriving on writer.closed.
		w := newStdinWire(t)
		ctx, cancel := context.WithCancelCause(bg)
		defer cancel(nil)
		_, stdin := spawnStdin(t, w.sandbox(nil), ctx, providerutils.SandboxProcessOptions{Command: "cat", Stdin: true})
		if err := stdin.Close(); err != nil {
			t.Fatalf("Close = %v", err)
		}
		kills, waits, _, closes := w.counts()
		if closes != 1 || kills != 0 || waits != 0 {
			t.Fatalf("closes=%d kills=%d waits=%d, want 1 0 0", closes, kills, waits)
		}
	})

	for _, locked := range []bool{false, true} {
		name := "false"
		if locked {
			name = "true"
		}
		// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > aborting the signal errors idle stdin when locked is %s
		t.Run("aborting the signal errors idle stdin when locked is "+name, func(t *testing.T) {
			// "locked" is whether a writer was taken before the abort: Go takes
			// Stdin() before (true) or after (false) the cancel. Not made:
			// writer.closed and writer.abort(reason) after the failure.
			w := newStdinWire(t)
			reason := errors.New("input cancelled")
			ctx, cancel := context.WithCancelCause(bg)
			defer cancel(nil)
			p, stdin := spawnStdin(t, w.sandbox(nil), ctx, providerutils.SandboxProcessOptions{Command: "cat", Stdin: true})
			cancel(reason)
			if !locked {
				stdin = p.(providerutils.WritableSandboxProcess).Stdin()
			}
			stdinEventually(t, "one kill", func() bool { k, _, _, _ := w.counts(); return k == 1 })
			if _, err := stdin.Write([]byte{1}); !errors.Is(err, reason) {
				t.Fatalf("Write = %v, want the abort reason", err)
			}
			time.Sleep(50 * time.Millisecond)
			kills, waits, data, closes := w.counts()
			if data != 0 || closes != 0 || kills != 1 || waits != 0 {
				t.Fatalf("data=%d closes=%d kills=%d waits=%d, want 0 0 1 0", data, closes, kills, waits)
			}
		})
	}

	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > propagates EOF failures from explicit stdin abortion
	t.Run("propagates EOF failures from explicit stdin abortion", func(t *testing.T) {
		// Close() stands in for writer.abort(reason): the EOF failure is the
		// returned error and exactly one EOF request is made.
		w := newStdinWire(t)
		w.stdinFn = func(int, stdinReq) (int, bool) { return 400, false }
		_, stdin := spawnStdin(t, w.sandbox(nil), bg, providerutils.SandboxProcessOptions{Command: "cat", Stdin: true})
		err := stdin.Close()
		if err == nil || !strings.Contains(err.Error(), "stdin failed") {
			t.Fatalf("Close = %v, want the EOF failure", err)
		}
		if _, _, _, closes := w.counts(); closes != 1 {
			t.Fatalf("close requests = %d, want 1", closes)
		}
	})

	for _, operation := range []string{"close", "write failure", "close failure"} {
		// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > removes only the stdin abort listener after %s
		t.Run("removes only the stdin abort listener after "+operation, func(t *testing.T) {
			// Not made: the addEventListener / removeEventListener identity
			// assertions (no listener registry on a context) and the "abort"
			// param (no writer.abort). Behaviour kept: after the stdin
			// settled, the later abort sends no further EOF and still kills
			// the process exactly once.
			w := newStdinWire(t)
			if operation != "close" {
				w.stdinFn = func(int, stdinReq) (int, bool) { return 400, false }
			}
			ctx, cancel := context.WithCancelCause(bg)
			defer cancel(nil)
			_, stdin := spawnStdin(t, w.sandbox(nil), ctx, providerutils.SandboxProcessOptions{Command: "cat", Stdin: true})
			switch operation {
			case "close":
				if err := stdin.Close(); err != nil {
					t.Fatal(err)
				}
			case "write failure":
				if _, err := stdin.Write([]byte{1}); err == nil {
					t.Fatal("Write succeeded, want the failure")
				}
			default:
				if err := stdin.Close(); err == nil {
					t.Fatal("Close succeeded, want the failure")
				}
			}
			_, _, _, closesBefore := w.counts()
			cancel(errors.New("later abort"))
			stdinEventually(t, "one kill", func() bool { k, _, _, _ := w.counts(); return k == 1 })
			time.Sleep(50 * time.Millisecond)
			kills, _, _, closes := w.counts()
			if closes != closesBefore || kills != 1 {
				t.Fatalf("closes %d -> %d, kills=%d, want unchanged and 1", closesBefore, closes, kills)
			}
		})
	}

	for _, operation := range []string{"wait", "kill"} {
		// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > removes the process abort listener after successful %s
		t.Run("removes the process abort listener after successful "+operation, func(t *testing.T) {
			// Not made: the listener identity assertion. Behaviour kept: after
			// a successful wait/kill the later abort does not kill again.
			w := newStdinWire(t)
			ctx, cancel := context.WithCancelCause(bg)
			defer cancel(nil)
			p, _ := spawnStdin(t, w.sandbox(nil), ctx, providerutils.SandboxProcessOptions{Command: "sleep 10"})
			if operation == "wait" {
				if _, err := p.Wait(); err != nil {
					t.Fatalf("Wait = %v", err)
				}
			} else if err := p.Kill(); err != nil {
				t.Fatalf("Kill = %v", err)
			}
			killsBefore, _, _, _ := w.counts()
			cancel(errors.New("later abort"))
			time.Sleep(100 * time.Millisecond)
			if kills, _, _, _ := w.counts(); kills != killsBefore {
				t.Fatalf("kills %d -> %d, want unchanged after a successful %s", killsBefore, kills, operation)
			}
		})
	}

	for _, operation := range []string{"wait", "kill"} {
		// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > keeps process cancellation active after failed %s
		t.Run("keeps process cancellation active after failed "+operation, func(t *testing.T) {
			// Not made: the listener identity assertions.
			w := newStdinWire(t)
			if operation == "wait" {
				w.waitStatus = 400
			} else {
				w.killStatus = func(n int) int {
					if n == 1 {
						return 400
					}
					return 0
				}
			}
			ctx, cancel := context.WithCancelCause(bg)
			defer cancel(nil)
			p, _ := spawnStdin(t, w.sandbox(nil), ctx, providerutils.SandboxProcessOptions{Command: "sleep 10"})
			var err error
			if operation == "wait" {
				_, err = p.Wait()
			} else {
				err = p.Kill()
			}
			if err == nil {
				t.Fatalf("%s succeeded, want the failure", operation)
			}
			killsBefore, _, _, _ := w.counts()
			cancel(errors.New("later abort"))
			stdinEventually(t, "one more kill", func() bool { k, _, _, _ := w.counts(); return k == killsBefore+1 })
		})
	}
}
