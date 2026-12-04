//go:build !windows

package harnessutil

import (
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/perfgate"
)

// The contract of two or more honest writers at once (r117 crharness R3):
// every guarded write ends in success or a TYPED refusal (ErrWriteProtectedPath,
// the "could not be verified" outcome of a file another writer replaced); never
// an untyped failure of the userland ("cannot run the guarded write",
// "a temp file could not be created" with a tool's stderr); never a success
// whose content is not at the requested name; nothing is left behind; nothing
// below a protected location changes. Writers to DIFFERENT files of the same
// directories must all succeed (the earlier mkdir race made one of them fail).
//
// The schedule is generated: writers x directory depth x same file / siblings x
// existing / new directory x a rendezvous of all writers just before their
// first guarded mkdir (the creation race of the shared directory), just before
// the rename, or none (seeded start offsets).
type r117crCase struct {
	n        int
	depth    int
	same     bool // all writers target one file; otherwise siblings
	existing bool // the directory (and, for same, the file) exists
	barrier  string
	seed     int64
}

func (c r117crCase) String() string {
	return fmt.Sprintf("n%d/depth%d/same=%v/existing=%v/barrier=%s/seed%d", c.n, c.depth, c.same, c.existing, c.barrier, c.seed)
}

func r117crBarrier(point string) map[string]r115hook {
	// every writer appends a line, then waits until n lines exist (a failure net of
	// 3000 x 10 ms, after which it goes on); later arrivals pass at once
	wait := func(file string) string {
		return `n=$(echo x >> "$R117_BAR/` + file + `"; wc -l < "$R117_BAR/` + file + `")
i=0
while [ "$(wc -l < "$R117_BAR/` + file + `")" -lt "$R117_N" ] && [ $i -lt 3000 ]; do sleep 0.01; i=$((i+1)); done`
	}
	switch point {
	case "mkdir":
		// the guarded mkdir is mkdir -- ./seg; the probe's mkdirs have no ./
		return map[string]r115hook{"mkdir": {before: r115inWork(`case "$*" in *"-- ./"*)
` + wait("mkdir") + `
;; esac`)}}
	case "mv":
		return map[string]r115hook{"mv": {before: r115inWork(`case "$*" in *".go-ai-write."*)
` + wait("mv") + `
;; esac`)}}
	}
	return nil
}

func TestR117crharnessConcurrentWritersContract(t *testing.T) {
	var cases []r117crCase
	for _, n := range []int{2, 3} {
		for _, depth := range []int{1, 2} {
			for _, same := range []bool{false, true} {
				for _, existing := range []bool{false, true} {
					if n == 3 && existing {
						continue // three writers: the creation race of a new directory
					}
					for _, b := range []string{"none", "mkdir", "mv"} {
						seeds := []int64{1}
						if b == "none" && n == 2 {
							seeds = []int64{1, 2}
						}
						for _, s := range seeds {
							cases = append(cases, r117crCase{n, depth, same, existing, b, s})
						}
					}
				}
			}
		}
	}
	if perfgate.RaceEnabled {
		// bash dominates the cost and the race detector sees only the Go side:
		// every third case, the creation-race cells (mkdir) always
		var kept []r117crCase
		for i, c := range cases {
			if i%3 == 0 || c.barrier == "mkdir" && !c.existing {
				kept = append(kept, c)
			}
		}
		cases = kept
	}
	r116revguardEach(t, func(t *testing.T, ts r115guardTools, _ *r115guardEnv) {
		for _, c := range cases {
			t.Run(c.String(), func(t *testing.T) { r117crRunCase(t, ts, c) })
		}
	})
}

func r117crRunCase(t *testing.T, ts r115guardTools, c r117crCase) {
	t.Helper()
	e := ts.env(t, r117crBarrier(c.barrier))
	bar := t.TempDir()
	e.sb.env = append(e.sb.env, "R117_BAR="+bar, fmt.Sprintf("R117_N=%d", c.n))
	dir := "d"
	if c.depth == 2 {
		dir = "d/e"
	}
	rel := func(i int) string {
		if c.same {
			return dir + "/cfg"
		}
		return fmt.Sprintf("%s/f%d", dir, i)
	}
	if c.existing {
		for i := 0; i < c.n; i++ {
			r116vgWriteFile(t, e.f.p(rel(i)), "old", 0o644)
		}
	}
	contents := make([]string, c.n)
	for i := range contents {
		contents[i] = strings.Repeat(string(rune('A'+i)), 1500+i)
	}
	before := e.snapshot()
	rng := rand.New(rand.NewSource(c.seed))
	offsets := make([]time.Duration, c.n)
	for i := range offsets {
		if c.barrier == "none" {
			offsets[i] = time.Duration(rng.Intn(4000)) * time.Microsecond
		}
	}
	errs := make([]error, c.n)
	var wg sync.WaitGroup
	for i := 0; i < c.n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			time.Sleep(offsets[i])
			errs[i] = guardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: e.sb, WorkDir: e.f.work, Path: e.f.p(rel(i)), Content: contents[i], WriteProtectedPaths: r113symlinkEntries}, false)
		}()
	}
	wg.Wait()
	ok := make([]bool, c.n)
	for i, err := range errs {
		ok[i] = err == nil
		if err != nil && !errors.Is(err, ErrWriteProtectedPath) && !strings.Contains(err.Error(), "could not be verified") {
			t.Errorf("writer %d failed untyped: %v", i, err)
		}
		if err != nil && !c.same {
			t.Errorf("writer %d to its own file failed: %v", i, err)
		}
	}
	for i := 0; i < c.n; i++ {
		got := e.read(rel(i))
		if c.same {
			anySuccess, match := false, false
			for j := 0; j < c.n; j++ {
				anySuccess = anySuccess || ok[j]
				match = match || (ok[j] && got == contents[j])
			}
			if anySuccess && !match {
				t.Errorf("a writer reported success but the shared file holds %d bytes, not the content of a writer that succeeded (ok=%v)", len(got), ok)
			}
			break
		}
		if ok[i] && got != contents[i] {
			t.Errorf("writer %d reported success but its file holds %d bytes", i, len(got))
		}
	}
	e.noTempLeft()
	if after := e.snapshot(); after != before {
		t.Error("a protected location changed")
	}
}

// A stat or chmod of /dev/fd/3 that fails once with "Bad file descriptor"
// (what macOS does intermittently in a freshly forked child, with the
// descriptor open in the shell) must not fail the write or the capability
// probe: the failed command runs again and the unchanged comparison decides.
// Every distinct stat -L / chmod command line of the probe and of the script
// fails on its first run (once for the whole case, whichever process runs it).
// A command that keeps failing still fails the write: the retry hides nothing.
func TestR117crharnessFdFlakeIsRetriedAndARealFailureIsNot(t *testing.T) {
	inject := func(persistent bool) map[string]r115hook {
		once := `key=$(printf '%s' "$*" | tr -c 'a-zA-Z0-9' _); if [ -n "$R117_PERSIST" ] || "$R_MKDIR" "$R117_BAR/inj.$key" 2>/dev/null; then echo "$R117_TOOL: cannot stat '/dev/fd/3': Bad file descriptor" >&2; exit 1; fi`
		fd := func(tool string) r115hook {
			return r115hook{before: `case "$*" in *"/dev/fd/3"*) R117_TOOL=` + tool + `; ` + once + `;; esac`}
		}
		return map[string]r115hook{"stat": fd("stat"), "chmod": fd("chmod")}
	}
	for _, persistent := range []bool{false, true} {
		for _, existing := range []bool{false, true} {
			t.Run(fmt.Sprintf("persistent=%v/existing=%v", persistent, existing), func(t *testing.T) {
				r116revguardEach(t, func(t *testing.T, ts r115guardTools, _ *r115guardEnv) {
					e := ts.env(t, inject(persistent))
					e.sb.env = append(e.sb.env, "R117_BAR="+t.TempDir())
					if persistent {
						e.sb.env = append(e.sb.env, "R117_PERSIST=1")
					}
					if existing {
						r116vgWriteFile(t, e.f.p("d/cfg"), "old", 0o640)
					}
					if ok, err := GuardedWriteSupported(t.Context(), e.sb); err != nil || ok == persistent {
						t.Fatalf("probe: supported=%v err=%v (a failing descriptor stat once: supported; always: not)", ok, err)
					}
					err := e.writeScript("d/cfg", "new content")
					if persistent {
						if err == nil {
							t.Fatal("the write succeeded although the descriptor stat always fails")
						}
						if got := e.read("d/cfg"); existing && got != "old" {
							t.Errorf("the target changed to %q", got)
						}
						return
					}
					if err != nil {
						t.Fatalf("a single failed descriptor stat / chmod failed the write: %v", err)
					}
					if got := e.read("d/cfg"); got != "new content" {
						t.Errorf("the target holds %q", got)
					}
					e.noTempLeft()
				})
			})
		}
	}
}
