//go:build !windows

package harnessutil

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The /dev/fd/3 retry (round 119): on macOS a stat or chmod of /dev/fd/3 fails
// twice in a row under load (1 in 12,000 calls), so the guard runs such a
// command up to N times (fd3_retry, no sleep) and stops at the first success.
// With N-1 consecutive failures of every such command line the probe and the
// write still verify and write the content; with N consecutive failures they
// fail closed ("could not be verified" / unsupported) and nothing is written.
// N is read from the script text, so the test follows the constant.
func r119fdAttempts(t *testing.T) int {
	t.Helper()
	m := regexp.MustCompile(`(?s)fd3_retry\(\) \{.*?-lt (\d+) \]`).FindStringSubmatch(guardedWriteBaseFunctions)
	if m == nil {
		t.Fatal("fd3_retry not found in the guard script")
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func TestR119harnessFdRetryBoundIsExact(t *testing.T) {
	n := r119fdAttempts(t)
	if n < 3 || n > 10 {
		t.Fatalf("attempts = %d: want a small fixed number (3..10)", n)
	}
	// every stat / chmod of the descriptor in the script goes through the function
	for _, name := range []string{"guardedWriteBaseFunctions", "guardedWriteProbeFunctions"} {
		src := map[string]string{"guardedWriteBaseFunctions": guardedWriteBaseFunctions, "guardedWriteProbeFunctions": guardedWriteProbeFunctions}[name]
		for _, l := range strings.Split(src, "\n") {
			if strings.Contains(l, "/dev/fd/3") && !strings.HasPrefix(strings.TrimSpace(l), "#") && !strings.Contains(l, "fd3_retry") && !strings.Contains(l, "exec 3>") {
				t.Errorf("%s: a use of /dev/fd/3 outside fd3_retry: %q", name, l)
			}
		}
	}
}

func TestR119harnessFdRetryNMinusOneVerifiesNFailsClosed(t *testing.T) {
	n := r119fdAttempts(t)
	for _, fails := range []int{1, n - 1, n} {
		for _, existing := range []bool{false, true} {
			t.Run(fmt.Sprintf("failures=%d/existing=%v", fails, existing), func(t *testing.T) {
				closed := fails >= n
				r116revguardEach(t, func(t *testing.T, ts r115guardTools, _ *r115guardEnv) {
					// the first `fails` runs of every distinct stat -L / chmod command line
					// of /dev/fd/3 fail with the macOS error, whichever process runs it
					count := fmt.Sprintf(`i=1; while [ "$i" -le "$R119_FAILS" ]; do if "$R_MKDIR" "$R119_BAR/inj.$key.$i" 2>/dev/null; then echo "$R119_TOOL: cannot stat '/dev/fd/3': Bad file descriptor" >&2; exit 1; fi; i=$((i+1)); done`)
					once := `key=$(printf '%s' "$*" | tr -c 'a-zA-Z0-9' _); ` + count
					fd := func(tool string) r115hook {
						return r115hook{before: `case "$*" in *"/dev/fd/3"*) R119_TOOL=` + tool + `; ` + once + `;; esac`}
					}
					e := ts.env(t, map[string]r115hook{"stat": fd("stat"), "chmod": fd("chmod")})
					// the probe runs with at most N-1 failures so the write itself is
					// reached; the probe at N failures is checked after the write
					probeFails := fails
					if probeFails >= n {
						probeFails = n - 1
					}
					e.sb.env = append(e.sb.env, "R119_BAR="+t.TempDir(), "R119_FAILS="+strconv.Itoa(probeFails))
					if existing {
						r116vgWriteFile(t, e.f.p("d/cfg"), "old", 0o640)
					}
					ok, err := GuardedWriteSupported(t.Context(), e.sb)
					if err != nil || !ok {
						t.Fatalf("probe with %d failures (N=%d): supported=%v err=%v", probeFails, n, ok, err)
					}
					e.sb.env = append(e.sb.env, "R119_BAR="+t.TempDir(), "R119_FAILS="+strconv.Itoa(fails)) // the write's own failures
					werr := e.writeScript("d/cfg", "new content")
					if closed {
						if werr == nil {
							t.Fatal("the write succeeded although every run of the descriptor command fails")
						}
						// a typed refusal (the script's own probe fails: unsupported, nothing touched; or
						// "could not be verified"): the edit needs approval, nothing was written
						if !errors.Is(werr, ErrGuardedWriteUnsupported) && !errors.Is(werr, ErrWriteProtectedPath) && !strings.Contains(werr.Error(), "could not be verified") {
							t.Errorf("closed with an untyped error: %v", werr)
						}
						if got := e.read("d/cfg"); existing && got != "old" {
							t.Errorf("the target changed to %q", got)
						}
						e.noTempLeft()
						return
					}
					if werr != nil {
						t.Fatalf("%d consecutive failures (N=%d) failed the write: %v", fails, n, werr)
					}
					if got := e.read("d/cfg"); got != "new content" {
						t.Errorf("the target holds %q", got)
					}
					e.noTempLeft()
				})
				if closed { // the probe itself at N failures: unsupported, never an error
					r116revguardEach(t, func(t *testing.T, ts r115guardTools, _ *r115guardEnv) {
						once := `key=$(printf '%s' "$*" | tr -c 'a-zA-Z0-9' _); i=1; while [ "$i" -le "$R119_FAILS" ]; do if "$R_MKDIR" "$R119_BAR/inj.$key.$i" 2>/dev/null; then echo "stat: Bad file descriptor" >&2; exit 1; fi; i=$((i+1)); done`
						h := r115hook{before: `case "$*" in *"/dev/fd/3"*) ` + once + `;; esac`}
						e := ts.env(t, map[string]r115hook{"stat": h, "chmod": h})
						e.sb.env = append(e.sb.env, "R119_BAR="+t.TempDir(), "R119_FAILS="+strconv.Itoa(fails))
						if ok, err := GuardedWriteSupported(t.Context(), e.sb); err != nil || ok {
							t.Fatalf("probe with %d failures (N=%d): supported=%v err=%v, want unsupported", fails, n, ok, err)
						}
					})
				}
			})
		}
	}
}
