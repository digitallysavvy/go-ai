package bridge

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness/internal/pidguard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Ports of the 974e80ec5a additions to harness/src/utils/stop-previous-bridge.test.ts.
//
// The sandbox reports isolated processes (a TS remote sandbox). Go's
// pidguard identify commands are answered from the current listing and not
// recorded; each guarded signal command is recorded in its TS form
// `kill -<SIG> <pids>` (an unguarded one as "BAD: <error>"), so the TS
// command counts and batch sizes are compared unchanged.

type r100carryaSandbox struct {
	providerutils.SandboxSession
	mu      sync.Mutex
	meta    string
	cmdline string
	// listing returns the process listing; killed reports whether any kill ran.
	listing func(killed bool) string
	// listingLength, when set, is the StdoutLength the listing reports.
	listingLength func(killed bool) int64
	killed        bool
	runs          []string
	opts          []providerutils.SandboxProcessOptions
	// table caches the parsed listing per killed state for identify answers.
	table map[bool]map[int]string
}

func (*r100carryaSandbox) ProcessesIsolatedFromHost(context.Context) bool { return true }

// lookup answers identity questions from the current listing; the caller
// holds s.mu.
func (s *r100carryaSandbox) lookup(pid int) (pidguard.FakeProcess, bool) {
	if s.table == nil {
		s.table = map[bool]map[int]string{}
	}
	starts, ok := s.table[s.killed]
	if !ok {
		starts = map[int]string{}
		for _, line := range strings.Split(s.listing(s.killed), "\n") {
			f := strings.Fields(line)
			if len(f) < 4 || strings.HasPrefix(f[2], "Z") {
				continue
			}
			if n, err := strconv.Atoi(f[0]); err == nil {
				starts[n] = strings.Join(f[3:], " ")
			}
		}
		s.table[s.killed] = starts
	}
	start, ok := starts[pid]
	if !ok {
		return pidguard.FakeProcess{}, false
	}
	cmd := ""
	if pid == 42 {
		cmd = s.cmdline
	}
	return pidguard.FakeProcess{Start: start, CommandLine: cmd}, true
}

func (s *r100carryaSandbox) ReadTextFile(context.Context, providerutils.SandboxReadTextFileOptions) (*string, error) {
	return &s.meta, nil
}

func (s *r100carryaSandbox) Run(_ context.Context, o providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if out, ok := pidguard.AnswerIdentify(o.Command, s.lookup); ok {
		return providerutils.SandboxRunResult{Stdout: out}, nil
	}
	if pidguard.IsSignal(o.Command) || strings.Contains(o.Command, "kill") {
		canonical, err := pidguard.ApplySignal(o.Command, s.lookup, func(int, string) {})
		if err != nil {
			canonical = "BAD: " + err.Error()
		}
		s.runs = append(s.runs, canonical)
		s.opts = append(s.opts, o)
		s.killed = true
		return providerutils.SandboxRunResult{}, nil
	}
	s.runs = append(s.runs, o.Command)
	s.opts = append(s.opts, o)
	switch {
	case strings.HasPrefix(o.Command, "{ tr "):
		return providerutils.SandboxRunResult{Stdout: s.cmdline}, nil
	}
	res := providerutils.SandboxRunResult{Stdout: s.listing(s.killed)}
	if s.listingLength != nil {
		res.StdoutLength = s.listingLength(s.killed)
	}
	return res, nil
}

func r100carryaStop(t *testing.T, s *r100carryaSandbox) {
	t.Helper()
	if s.meta == "" {
		s.meta = `{"type":"claude-code","state":"waiting","port":4319,"pid":42}`
	}
	s.cmdline = "node bridge.mjs --bridge-state-dir " + portcarryharStateDir + " "
	if err := StopPreviousBridge(context.Background(), StopPreviousBridgeOptions{
		Sandbox: s, BridgeStateDir: portcarryharStateDir, BridgeType: "claude-code", GracePeriod: time.Second,
	}); err != nil {
		t.Fatal(err)
	}
}

func (s *r100carryaSandbox) killRuns() []string {
	var out []string
	for _, r := range s.runs {
		if strings.HasPrefix(r, "kill -TERM ") || strings.HasPrefix(r, "BAD: ") {
			out = append(out, r)
		}
	}
	return out
}

func r100carryaPids(runs []string) []int {
	var out []int
	for _, r := range runs {
		for _, f := range strings.Fields(strings.TrimPrefix(r, "kill -TERM "))[0:] {
			n, _ := strconv.Atoi(f)
			out = append(out, n)
		}
	}
	return out
}

// r100carryaListingSteps parses a listing of n children of pid 42 and walks
// its tree; it returns the work counted by the list and the tree size.
func r100carryaListingSteps(n int) (steps, tree int) {
	var b strings.Builder
	b.WriteString("42 1 S 1042\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "%d 42 S 1\n", 10_000+i)
	}
	pl := parseProcesses(b.String(), false)
	tree = len(processTree(42, pl))
	return pl.steps, tree
}

// TS 'handles large process lists linearly and caps parsed entries'. The
// linear half is proven by counted work, not by a wall clock: doubling the
// listing must about double the steps (a quadratic walk quadruples them).
func TestR100carryaStopPreviousBridgeLargeListLinearAndCapped(t *testing.T) {
	var b strings.Builder
	b.WriteString("42 1 S 1042\n")
	for i := 10_000; i < 50_000; i++ {
		fmt.Fprintf(&b, "%d 42 S 1\n", i)
	}
	full := b.String()
	s := &r100carryaSandbox{listing: func(killed bool) string {
		if killed {
			return ""
		}
		return full
	}}
	r100carryaStop(t, s)
	pids := r100carryaPids(s.killRuns())
	if len(pids) != 10_000 || pids[0] != 42 {
		t.Fatalf("signalled %d pids, first %d; want 10000 starting at 42", len(pids), pids[0])
	}
	small, treeSmall := r100carryaListingSteps(2000)
	large, treeLarge := r100carryaListingSteps(4000)
	if treeSmall != 2001 || treeLarge != 4001 {
		t.Fatalf("tree sizes %d, %d", treeSmall, treeLarge)
	}
	if small == 0 || large > 2*small+16 {
		t.Fatalf("work for 4000 entries = %d, for 2000 = %d: not linear", large, small)
	}
	// Listing order is kept: the first 9999 children in the listing.
	if pids[1] != 10_000 || pids[9999] != 10_000+9998 {
		t.Fatalf("children out of listing order: %d ... %d", pids[1], pids[9999])
	}
}

// TS 'batches kill commands when the process tree exceeds 500 pids'.
func TestR100carryaStopPreviousBridgeBatchesKill(t *testing.T) {
	var b strings.Builder
	b.WriteString("42 1 S 1042\n")
	for pid := 100; pid < 1300; pid++ {
		fmt.Fprintf(&b, "%d 42 S 1\n", pid)
	}
	full := b.String()
	s := &r100carryaSandbox{listing: func(killed bool) string {
		if killed {
			return ""
		}
		return full
	}}
	r100carryaStop(t, s)
	runs := s.killRuns()
	if len(runs) != 3 {
		t.Fatalf("kill runs = %d, want 3", len(runs))
	}
	var sizes []int
	for _, r := range runs {
		sizes = append(sizes, len(strings.Fields(strings.TrimPrefix(r, "kill -TERM "))))
	}
	if sizes[0] != 500 || sizes[1] != 500 || sizes[2] != 201 {
		t.Fatalf("batch sizes = %v", sizes)
	}
	if !strings.HasPrefix(runs[0], "kill -TERM 42 ") {
		t.Fatalf("first batch = %.30s", runs[0])
	}
}

// TS 'handles parent-child cycles without looping'.
func TestR100carryaStopPreviousBridgeCycle(t *testing.T) {
	s := &r100carryaSandbox{listing: func(killed bool) string {
		if killed {
			return ""
		}
		return "42 44 S 1042\n43 42 S 1043\n44 43 S 1044\n"
	}}
	r100carryaStop(t, s)
	if got := s.killRuns(); len(got) != 1 || got[0] != "kill -TERM 42 43 44" {
		t.Fatalf("kill runs = %q", got)
	}
	if len(s.runs) != 4 {
		t.Fatalf("runs = %q", s.runs)
	}
}

// TS 'passes maxOutputLength and ignores a truncated trailing line'.
func TestR100carryaStopPreviousBridgeTruncatedListing(t *testing.T) {
	const truncated = "42 1 S 1042\n43 42 S 1043\n44 42 S 10"
	s := &r100carryaSandbox{
		listing: func(killed bool) string {
			if killed {
				return ""
			}
			return truncated
		},
		listingLength: func(killed bool) int64 {
			if killed {
				return 0
			}
			return int64(len(truncated)) + 100
		},
	}
	r100carryaStop(t, s)
	if got := s.killRuns(); len(got) != 1 || got[0] != "kill -TERM 42 43" {
		t.Fatalf("kill runs = %q", got)
	}
	if s.opts[0].MaxOutputLength != maxCmdlineOutputLength || s.opts[1].MaxOutputLength != maxProcessListOutputLength ||
		s.opts[len(s.opts)-1].MaxOutputLength != maxProcessListOutputLength {
		t.Fatalf("maxOutputLength = %d / %d", s.opts[0].MaxOutputLength, s.opts[1].MaxOutputLength)
	}
}

// Without a reported length (zero means omitted) the last line is kept, even
// with no trailing newline.
func TestR100carryaStopPreviousBridgeNotTruncatedKeepsLastLine(t *testing.T) {
	s := &r100carryaSandbox{listing: func(killed bool) string {
		if killed {
			return ""
		}
		return "42 1 S 1042\n43 42 S 1043"
	}}
	r100carryaStop(t, s)
	if got := s.killRuns(); len(got) != 1 || got[0] != "kill -TERM 42 43" {
		t.Fatalf("kill runs = %q", got)
	}
}

// The reported stream length counts UTF-16 code units, like JS `.length`.
func TestR100carryaUTF16Length(t *testing.T) {
	for in, want := range map[string]int{"": 0, "abc": 3, "é": 1, "\U0001F600": 2, "a\U0001F600b": 4} {
		if got := utf16Length(in); got != want {
			t.Errorf("utf16Length(%q) = %d, want %d", in, got, want)
		}
	}
	// 4 code units of text reported as 4 units is not truncated.
	if p := parseProcesses("42 1 S 1\n43 42 S 1", false); len(p.byPID) != 2 {
		t.Fatalf("entries = %d", len(p.byPID))
	}
}

// The process count cap applies to the parse, and a duplicate pid keeps its
// first position.
func TestR100carryaParseProcessesCapAndOrder(t *testing.T) {
	p := parseProcesses("5 1 S a\n3 1 S b\n5 3 S c\n", false)
	if len(p.order) != 2 || p.order[0] != 5 || p.order[1] != 3 || p.byPID[5].parent != 3 {
		t.Fatalf("order %v entries %v", p.order, p.byPID)
	}
	var b strings.Builder
	for i := 1; i <= maxProcessCount+5; i++ {
		fmt.Fprintf(&b, "%d 1 S x\n", i)
	}
	if got := len(parseProcesses(b.String(), false).byPID); got != maxProcessCount {
		t.Fatalf("parsed %d, want %d", got, maxProcessCount)
	}
}

// TS 'does not glob-expand filenames when reading crafted /proc stat lines'.
// TS: packages/harness/src/utils/stop-previous-bridge.test.ts :: stopPreviousBridge > does not glob-expand filenames when reading crafted /proc stat lines
func TestR100carryaListProcessesDoesNotGlobExpand(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatalf("the process listing script needs bash, as in TS: %v", err)
	}
	work := t.TempDir()
	proc := filepath.Join(work, "proc")
	for _, d := range []string{"42", "99", "100", "self"} {
		if err := os.MkdirAll(filepath.Join(proc, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(proc, "self", "stat"), "1 (sh) S 0\n")
	write(filepath.Join(proc, "42", "stat"), "42 (node) S 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 1042 0\n")
	write(filepath.Join(proc, "99", "stat"), "99 (a0000*\n) S 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 1099 0\n")
	write(filepath.Join(proc, "100", "stat"), "100 (a) S 42\n) S 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 1100 0\n")
	write(filepath.Join(work, "(a0000\n10000 42 S 1\n10001 42 S 1"), "")

	script := strings.ReplaceAll(listProcessesCommand, "/proc", proc)
	cmd := exec.Command(bash, "-c", script)
	cmd.Dir = work
	cmd.Stdin = nil
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != "42 1 S 1042" {
		t.Fatalf("listing = %q", got)
	}
}

// A well-formed stat line whose start-time field is a glob: `set -f` keeps it
// from expanding against the working directory (no TS twin; isolates the
// `set -f` defence from the `case` and `${20}` guards).
func TestR100carryaListProcessesKeepsGlobStartTimeLiteral(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}
	work := t.TempDir()
	proc := filepath.Join(work, "proc")
	for _, d := range []string{"98", "self"} {
		if err := os.MkdirAll(filepath.Join(proc, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range map[string]string{
		filepath.Join(proc, "self", "stat"): "1 (sh) S 0\n",
		filepath.Join(proc, "98", "stat"):   "98 (x) S 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 * 0\n",
		filepath.Join(work, "evil"):         "",
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(bash, "-c", strings.ReplaceAll(listProcessesCommand, "/proc", proc))
	cmd.Dir = work
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != "98 1 S *" {
		t.Fatalf("listing = %q", got)
	}
}

// TS `Number(id)` reads exponent and hex text and `Number.isSafeInteger`
// rejects what a double cannot hold exactly; a parent that is not a number
// matches no pid.
func TestR100carryaParseProcessesJSNumberSemantics(t *testing.T) {
	p := parseProcesses("1e3 1 S a\n0x1A 1 S b\n9007199254740993 1 S c\n7.5 1 S d\n-4 1 S e\n8 abc S f\n9 1e2 S g\n", false)
	for _, pid := range []int{1000, 26, 8, 9} {
		if _, ok := p.byPID[pid]; !ok {
			t.Errorf("pid %d missing from %v", pid, p.order)
		}
	}
	if len(p.byPID) != 4 {
		t.Errorf("entries = %v, want exactly 1000, 26, 8, 9", p.order)
	}
	if p.byPID[8].parent != 0 || p.byPID[9].parent != 100 {
		t.Errorf("parents = %d, %d; want 0 (NaN) and 100", p.byPID[8].parent, p.byPID[9].parent)
	}
}

// Remaining assertions of TS 'terminates after two unanswered pings and starts a
// fresh heartbeat on reconnect' (the older twin does not deliver an event first):
// the cursor of the delivered event rides the resume on the new socket, and the
// new socket gets its own heartbeat that does not terminate it.
func TestR100carryaKeepAliveResumeCarriesCursorAndNewHeartbeat(t *testing.T) {
	ch, c, k := portcarryharChannel(t, portcarryharTick, nil)
	mustOpen(t, ch)
	first := c.at(0)
	first.deliverRaw([]byte(`{"type":"finish","seq":7}`))
	// The frame is handled on the channel's queue: the cursor must have
	// moved before the socket is terminated, or the resume carries the old one.
	waitFor(t, 2*time.Second, func() bool { return ch.LastSeenEventID() == 7 })
	k.fire(t, 0)
	k.fire(t, 0)
	k.fire(t, 0) // two pings unanswered: the silent socket is terminated
	waitFor(t, 2*time.Second, func() bool { return c.count() == 2 && k.count() == 2 })
	second := c.at(1)
	waitFor(t, 2*time.Second, func() bool {
		second.sentMu.Lock()
		defer second.sentMu.Unlock()
		return len(second.sent) > 0
	})
	second.sentMu.Lock()
	got := second.sent[0]
	second.sentMu.Unlock()
	if got != `{"type":"resume","lastSeenEventId":7}` {
		t.Fatalf("first frame on the new socket = %s", got)
	}
	k.fire(t, 1)
	if got := second.pings.Load(); got != 1 {
		t.Fatalf("pings on the new socket = %d, want 1", got)
	}
	if second.isClosed() {
		t.Fatal("the new socket was terminated after one ping")
	}
	if n := first.pings.Load(); n != 2 {
		t.Fatalf("pings on the retired socket = %d, want 2", n)
	}
}
