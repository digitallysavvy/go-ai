package adversarial

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup"
)

// DefaultChildTest is the test function a package must define for the runner
// to re-execute: func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }.
const DefaultChildTest = "TestAdversarialChild"

// childPipeGrace bounds how long Run waits for the output pipes of a child
// whose process left the group.
const childPipeGrace = 2 * time.Second

// cycleStack is the stack limit for a cyclic kind in the child.
const cycleStack = 64 << 20

const (
	envEntry   = "ADVERSARIAL_ENTRY"
	envKinds   = "ADVERSARIAL_KINDS"
	envTimeout = "ADVERSARIAL_PERKIND_MS"
	envWallNet = "ADVERSARIAL_WALLNET_MS"
	marker     = "ADVERSARIAL|"
)

// RunOptions tunes Run and Matrix. The zero value is usable.
type RunOptions struct {
	// ChildTest is the name of the child test function (default DefaultChildTest).
	ChildTest string
	// PerKind bounds the CPU time (user plus system, process-wide) one call may
	// use in the child (default 10 s). CPU time does not advance while a loaded
	// runner keeps the child off the CPU, so a starved machine cannot fail a
	// case that is cheap; a spin or an exponential blow-up still burns it. On a
	// platform without getrusage it is a wall-clock bound.
	PerKind time.Duration
	// WallNet bounds the wall-clock time of one call (default max(6 x PerKind,
	// 60 s)). It exists only to end a call that blocks without using CPU (a
	// deadlock on a channel or a lock), so it is far above any starved runner's
	// slowdown.
	WallNet time.Duration
	// Overall bounds one child process by wall clock (default 10 minutes; a
	// hang net for the whole child, not a speed requirement).
	Overall time.Duration
	// Only restricts Matrix to these entry names (default all).
	Only []string
	// AllowEmpty lets Matrix pass with no registered entry.
	AllowEmpty bool
}

func (o RunOptions) withDefaults() RunOptions {
	if o.ChildTest == "" {
		o.ChildTest = DefaultChildTest
	}
	if o.PerKind <= 0 {
		o.PerKind = 10 * time.Second
	}
	if o.WallNet <= 0 {
		o.WallNet = max(6*o.PerKind, time.Minute)
	}
	if o.Overall <= 0 {
		o.Overall = 10 * time.Minute
	}
	return o
}

// Crash is a child that died on one kind.
type Crash struct {
	Kind   string
	Reason string // "stack overflow", "timeout", "out of memory", "deadlock", "exit"
	Tail   string // last lines of the child's output
}

// Report is the result of running one entry over its kinds.
type Report struct {
	Entry    string
	Outcomes map[string]Outcome
	Crashes  []Crash
	Skipped  map[string]string // kind -> reason from Entry.Skip
}

// Canonical returns stable bytes (one line per kind, sorted by name) for a
// golden file: the outcome of each completed kind and a crash marker.
func (r *Report) Canonical() []byte {
	lines := map[string]string{}
	for k, o := range r.Outcomes {
		b, _ := json.Marshal(o)
		lines[k] = string(b)
	}
	for _, c := range r.Crashes {
		lines[c.Kind] = "CRASH " + c.Reason
	}
	names := make([]string, 0, len(lines))
	for k := range lines {
		names = append(names, k)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	for _, k := range names {
		fmt.Fprintf(&buf, "%s\t%s\n", k, lines[k])
	}
	return buf.Bytes()
}

// RunChild is the body of the child test. Without the runner's environment it
// skips, so it is harmless in a normal run.
func RunChild(t *testing.T) {
	name := os.Getenv(envEntry)
	if name == "" {
		t.Skip("child of adversarial.Run; not a test on its own")
	}
	e, ok := Lookup(name)
	if !ok {
		t.Fatalf("entry %q is not registered in this test binary", name)
	}
	// A cyclic kind overflows whatever the limit is, so cap it low (the child
	// ends in milliseconds). Any other kind runs with the production limit: a
	// legal 10,000-level value needs far more than 8 MB in a reflection walk.
	prodStack := debug.SetMaxStack(cycleStack)
	perKind := 10 * time.Second
	if ms, err := strconv.Atoi(os.Getenv(envTimeout)); err == nil && ms > 0 {
		perKind = time.Duration(ms) * time.Millisecond
	}
	wallNet := time.Minute
	if ms, err := strconv.Atoi(os.Getenv(envWallNet)); err == nil && ms > 0 {
		wallNet = time.Duration(ms) * time.Millisecond
	}
	for _, kn := range strings.Split(os.Getenv(envKinds), ",") {
		if kn == "" {
			continue
		}
		kd, ok := KindByName(kn)
		if !ok {
			t.Fatalf("%v: %q", ErrUnknownKind, kn)
		}
		if kd.Cyclic {
			debug.SetMaxStack(cycleStack)
		} else {
			debug.SetMaxStack(prodStack)
		}
		_, _ = fmt.Fprintf(os.Stdout, "%sBEGIN|%s\n", marker, kn)
		done := make(chan Outcome, 1)
		began := time.Now()
		cpu0, haveCPU := processCPU()
		go func() { done <- Invoke(e, kd) }()
		tick := time.NewTicker(50 * time.Millisecond)
	wait:
		for {
			select {
			case o := <-done:
				tick.Stop()
				b, _ := json.Marshal(o)
				_, _ = fmt.Fprintf(os.Stdout, "%sTIME|%s|%d\n", marker, kn, time.Since(began).Milliseconds())
				_, _ = fmt.Fprintf(os.Stdout, "%sEND|%s|%s\n", marker, kn, b)
				break wait
			case <-tick.C:
				wall := time.Since(began)
				if haveCPU {
					if cpu, ok := processCPU(); ok && cpu-cpu0 > perKind {
						_, _ = fmt.Fprintf(os.Stdout, "%sTIMEOUT|%s\n", marker, kn)
						_, _ = fmt.Fprintf(os.Stdout, "adversarial: kind %q used %v of CPU (bound %v) after %v of wall time: a spin or a super-linear walk\n", kn, cpu-cpu0, perKind, wall)
						os.Exit(3)
					}
				} else if wall > perKind {
					_, _ = fmt.Fprintf(os.Stdout, "%sTIMEOUT|%s\n", marker, kn)
					os.Exit(3)
				}
				if wall > wallNet {
					_, _ = fmt.Fprintf(os.Stdout, "%sTIMEOUT|%s\n", marker, kn)
					_, _ = fmt.Fprintf(os.Stdout, "adversarial: kind %q blocked for %v of wall time without finishing (hang net %v): a deadlock\n", kn, wall, wallNet)
					os.Exit(3)
				}
			}
		}
	}
}

// Run runs the entry over its kinds in child processes, restarting after a
// crash so every kind gets an outcome or an attributed crash.
func Run(e Entry, opts RunOptions) (*Report, error) {
	opts = opts.withDefaults()
	if err := e.validate(); err != nil {
		return nil, err
	}
	rep := &Report{Entry: e.Name, Outcomes: map[string]Outcome{}, Skipped: map[string]string{}}
	var todo []string
	for _, k := range e.KindsFor() {
		if why, skip := e.Skip[k.Name]; skip {
			rep.Skipped[k.Name] = why
			continue
		}
		todo = append(todo, k.Name)
	}
	if len(todo) == 0 {
		return rep, fmt.Errorf("adversarial: entry %q runs no kind (every kind is skipped or the kind set is empty): a matrix of nothing proves nothing", e.Name)
	}
	for len(todo) > 0 {
		done, crash, err := runChild(e.Name, todo, opts)
		if err != nil {
			return rep, err
		}
		for kn, o := range done {
			rep.Outcomes[kn] = o
		}
		rest := todo[:0:0]
		for _, kn := range todo {
			if _, ok := done[kn]; ok {
				continue
			}
			if crash != nil && kn == crash.Kind {
				continue
			}
			rest = append(rest, kn)
		}
		if crash != nil {
			rep.Crashes = append(rep.Crashes, *crash)
		} else if len(rest) > 0 {
			return rep, fmt.Errorf("adversarial: child for %q finished without running kinds %v and without a crash; is %s defined in this package (func %s(t *testing.T) { adversarial.RunChild(t) })?", e.Name, rest, opts.ChildTest, opts.ChildTest)
		}
		todo = rest
	}
	return rep, nil
}

func runChild(entry string, kinds []string, opts RunOptions) (map[string]Outcome, *Crash, error) {
	ctx, cancel := context.WithTimeout(context.Background(), opts.Overall)
	defer cancel()
	cmd := exec.Command(os.Args[0], "-test.run=^"+opts.ChildTest+"$", "-test.count=1")
	cmd.Env = append(os.Environ(),
		envEntry+"="+entry,
		envKinds+"="+strings.Join(kinds, ","),
		envTimeout+"="+strconv.Itoa(int(opts.PerKind/time.Millisecond)),
		envWallNet+"="+strconv.Itoa(int(opts.WallNet/time.Millisecond)),
	)
	cmd.Stdin = nil
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	// The child runs in its own process group and the whole group is killed at
	// the overall limit and when the child ends: a process an entry started
	// cannot outlive the child.
	runErr := procgroup.Run(ctx, cmd, childPipeGrace)
	if os.Getenv("ADVERSARIAL_PROFILE") != "" {
		for _, line := range strings.Split(buf.String(), "\n") {
			if strings.HasPrefix(line, marker+"TIME|") {
				fmt.Fprintf(os.Stderr, "ADVPROFILE %s %s\n", entry, strings.TrimPrefix(line, marker+"TIME|"))
			}
		}
	}
	return interpretChild(entry, kinds, buf.String(), runErr, ctx.Err(), opts)
}

// interpretChild turns the output and exit status of one child process into
// the outcomes of the kinds that finished and the crash, if any, that ended
// it. ctxErr is the overall-limit context's error.
func interpretChild(entry string, kinds []string, out string, runErr, ctxErr error, opts RunOptions) (map[string]Outcome, *Crash, error) {
	done := map[string]Outcome{}
	last, lastEnded, timedOut := "", true, ""
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if !strings.HasPrefix(line, marker) {
			continue
		}
		f := strings.SplitN(strings.TrimPrefix(line, marker), "|", 3)
		switch f[0] {
		case "BEGIN":
			last, lastEnded = f[1], false
		case "END":
			var o Outcome
			if len(f) == 3 && json.Unmarshal([]byte(f[2]), &o) == nil {
				done[f[1]] = o
				lastEnded = true
			}
		case "TIMEOUT":
			timedOut = f[1]
		}
	}
	if runErr == nil || lastEnded {
		if ctxErr != nil {
			return done, nil, fmt.Errorf("adversarial: child for %q exceeded the overall limit %v", entry, opts.Overall)
		}
		if runErr != nil {
			// No kind was running, yet the child failed: a data race the race
			// detector found (it fails the test at exit), a goroutine that
			// died after the last kind, or a failure before the first. The
			// kinds' outcomes are not a pass.
			return done, nil, fmt.Errorf("adversarial: child for %q exited with %v outside any kind (%d of %d kinds finished); output tail:\n%s", entry, runErr, len(done), len(kinds), tail(out, 1500))
		}
		return done, nil, nil
	}
	reason := "exit"
	switch {
	case timedOut != "":
		reason = "timeout"
	case strings.Contains(out, "stack overflow") || strings.Contains(out, "goroutine stack exceeds"):
		reason = "stack overflow"
	case strings.Contains(out, "out of memory"):
		reason = "out of memory"
	case strings.Contains(out, "all goroutines are asleep"):
		reason = "deadlock"
	case ctxErr != nil:
		reason = "overall limit"
	}
	return done, &Crash{Kind: last, Reason: reason, Tail: tail(out, 1500)}, nil
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}

// Check applies the entry's policy to a report and fails t for every crash and
// every violated outcome, each message naming the entry and the kind.
func Check(t testing.TB, e Entry, rep *Report) {
	t.Helper()
	for _, c := range rep.Crashes {
		t.Errorf("%s: child died (%s) on kind %q; the value is adversarial.KindByName(%q).Build()\n  output tail:\n%s", e.Name, c.Reason, c.Kind, c.Kind, c.Tail)
	}
	for _, k := range e.KindsFor() {
		if why, ok := rep.Skipped[k.Name]; ok {
			t.Logf("%s: kind %q skipped: %s", e.Name, k.Name, why)
			continue
		}
		o, ok := rep.Outcomes[k.Name]
		if !ok {
			continue // crashed; already reported
		}
		if err := Verify(e, k, o); err != nil {
			t.Error(err)
		}
	}
}

// Matrix runs every registered entry (or opts.Only) as a parallel subtest:
// Run, then Check. It fails when no entry is registered.
func Matrix(t *testing.T, opts RunOptions) {
	t.Helper()
	opts = opts.withDefaults()
	es := Entries()
	if len(opts.Only) > 0 {
		var sel []Entry
		for _, e := range es {
			if contains(opts.Only, e.Name) {
				sel = append(sel, e)
			}
		}
		es = sel
	}
	if len(es) == 0 && !opts.AllowEmpty {
		t.Fatal("no adversarial entry registered in this package; add adversarial.Register(adversarial.Entry{Name: \"<pkg>.<func>\", ...}) in an init function of a _test.go file")
	}
	for _, e := range es {
		t.Run(e.Name, func(t *testing.T) {
			t.Parallel()
			rep, err := Run(e, opts)
			if err != nil {
				t.Fatal(err)
			}
			Check(t, e, rep)
		})
	}
}
