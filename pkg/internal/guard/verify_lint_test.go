package guard

import (
	"strings"
	"testing"
)

// The verifier's evasions of the C3 and C8 lints, planted as sources. Each
// "caught" case must produce a finding; each "clean" case none.

const vHead = "package p\nimport \"" + guardPath + "\"\n"

func TestGuardVerifyLintTerminalEvasions(t *testing.T) {
	caught := map[string]string{
		"defer-named-func":     "func f(ch chan int) { guard.Go(\"x\", func() { defer closeAll(ch); work() }, nil) }\nfunc closeAll(ch chan int) { close(ch) }",
		"defer-method":         "func f(s S) { guard.Go(\"x\", func() { defer s.cleanup(); work() }, nil) }\nfunc (s S) cleanup() { close(s.c) }",
		"defer-closure-helper": "func f(s S) { guard.Go(\"x\", func() { defer func() { helper(s) }(); work() }, nil) }\nfunc helper(s S) { s.wg.Done() }",
		"defer-two-levels":     "func f(s S) { guard.Go(\"x\", func() { defer a(); work() }, nil) }\nfunc a() { b() }\nfunc b() { close(c) }",
		"method-value":         "func f(s S) { fin := s.finishAll; guard.Go(\"x\", func() { defer fin(); work() }, nil) }\nfunc (s S) finishAll() { close(s.c) }",
		"same-name-shadow":     "func f(s S) { guard.Go(\"x\", s.run, nil) }\nfunc (s S) run() { defer close(s.c) }\nfunc (o O) run() { work() }",
		"paren-close":          "func f(ch chan int) { guard.Go(\"x\", func() { defer (close)(ch) }, nil) }",
		"send-in-defer":        "func f(ch chan int) { guard.Go(\"x\", func() { defer func() { ch <- 1 }() }, nil) }",
		"cond-broadcast":       "func f(s S) { guard.Go(\"x\", func() { defer s.cond.Broadcast() }, nil) }",
		"go-as-value":          "func f(ch chan int) { g := guard.Go; g(\"x\", func() { defer close(ch) }, nil) }",
		"package-level-var":    "var run = func(ch chan int) { guard.Go(\"x\", func() { defer close(ch) }, nil) }",
		"owner-cancel-alias":   "func f(s S) { guard.Go(\"x\", func() { cancel := s.cancel; defer cancel(); work() }, nil) }",
		"dot-import":           "func f(ch chan int) { Go(\"x\", func() { defer close(ch) }, nil) }",
	}
	for name, src := range caught {
		head := vHead
		if name == "dot-import" {
			head = "package p\nimport . \"" + guardPath + "\"\n"
		}
		if got := lintTerminal(parseSources(t, map[string]string{name + ".go": head + src})); len(got) == 0 {
			t.Errorf("%s: the lint does not see it", name)
		}
	}
	clean := map[string]string{
		"defer-unlock-helper": "func f(s S) { guard.Go(\"x\", func() { defer s.unlockAll(); work() }, nil) }\nfunc (s S) unlockAll() { s.mu.Unlock() }",
		"helper-in-done":      "func f(s S) { guard.Go(\"x\", func() { work() }, func(*guard.Fault) { s.closeAll() }) }\nfunc (s S) closeAll() { close(s.c) }",
		"local-with-cancel":   "func f() { guard.Go(\"x\", func() { ctx, cancel := context.WithCancel(bg); defer cancel(); work(ctx) }, nil) }",
		"other-run-publishes": "func f(s S) { guard.Go(\"x\", s.run, nil) }\nfunc (s S) run() { work() }\nfunc (o O) other() { close(o.c) }",
	}
	for name, src := range clean {
		if got := lintTerminal(parseSources(t, map[string]string{name + ".go": vHead + src})); len(got) != 0 {
			t.Errorf("%s: false positive %v", name, got)
		}
	}
}

func TestGuardVerifyLintIsolatedEvasions(t *testing.T) {
	caught := map[string]string{
		"call":         "func f() { guard.CallIsolated(nil, \"x\", nil, nil) }",
		"method-value": "func f() { iso := guard.CallIsolated; iso(nil, \"x\", nil, nil) }",
		"package-var":  "var iso = guard.CallIsolated",
		"package-lit":  "var run = func() { guard.CallIsolated(nil, \"x\", nil, nil) }",
		"as-argument":  "func f() { use(guard.CallIsolated) }",
	}
	for name, src := range caught {
		sites := isolatedSites(parseSources(t, map[string]string{name + ".go": vHead + src}))
		if len(sites) == 0 {
			t.Errorf("%s: the isolated-site lint does not see it", name)
		}
	}
	dot := isolatedSites(parseSources(t, map[string]string{"dot.go": "package p\nimport . \"" + guardPath + "\"\nfunc f() { CallIsolated(nil, \"x\", nil, nil) }"}))
	if len(dot) == 0 {
		t.Error("dot import: the isolated-site lint does not see it")
	}
}

func TestGuardVerifyLintGoNeedsDone(t *testing.T) {
	bad := map[string]string{
		"nil-done":   "func f() { guard.Go(\"x\", work, nil) }",
		"no-done":    "func f() { guard.Go(\"x\", work) }",
		"in-package": "var v = func() { guard.Go(\"x\", work, nil) }",
	}
	for name, src := range bad {
		if got := goWithoutDone(parseSources(t, map[string]string{name + ".go": vHead + src})); len(got) != 1 {
			t.Errorf("%s: %v", name, got)
		}
	}
	if got := goWithoutDone(parseSources(t, map[string]string{"ok.go": vHead + "func f() { guard.Go(\"x\", work, func(*guard.Fault) {}) }"})); len(got) != 0 {
		t.Errorf("false positive %v", got)
	}
}

// passthrough fixtures: websocket.Session.Go-like wrappers.
const (
	vPassDef = vHead + `type S struct{}
func (s *S) Go(what string, fn func()) { guard.Go(what, func() { fn() }, func(*guard.Fault) {}) }
func Run(what string, fn func()) { guard.Go(what, fn, func(*guard.Fault) {}) }
func Two(fn func()) { Run("two", fn) }
func Three(fn func()) { Two(func() { fn() }) }
`
	vNoGuard = "package q\n"
)

func lintDirs(t *testing.T, dirs map[string]map[string]string) []finding {
	t.Helper()
	m := map[string][]srcFile{}
	for dir, srcs := range dirs {
		m[dir] = parseSources(t, srcs)
	}
	return lintTerminalModule(m)
}

// TestGuardVerifyLintPassthrough: a body handed to a passthrough of guard.Go
// (method, function, two and three levels, in another package, a method value)
// is checked as a guarded body.
func TestGuardVerifyLintPassthrough(t *testing.T) {
	caught := map[string]string{
		"method":       "func f(s *S, ch chan int) { s.Go(\"x\", func() { defer close(ch); work() }) }",
		"function":     "func f(ch chan int) { Run(\"x\", func() { defer close(ch); work() }) }",
		"two-level":    "func f(ch chan int) { Two(func() { defer close(ch) }) }",
		"three-level":  "func f(ch chan int) { Three(func() { defer close(ch) }) }",
		"method-value": "func f(s *S) { s.Go(\"x\", s.run) }\nfunc (s *S) run() { defer s.finishAll() }\nfunc (s *S) finishAll() { close(s.c) }",
		"owner-cancel": "func f(s *S) { s.Go(\"x\", func() { defer s.cancel(); work() }) }",
		"caller-hook":  "func f(s *S) { s.Go(\"x\", func() { defer s.releaseText(); work() }) }",
		"unresolvable": "func f(s *S) { s.Go(\"x\", mk()) }",
	}
	for name, src := range caught {
		got := lintDirs(t, map[string]map[string]string{"p": {"def.go": vPassDef, "use.go": vHead + src}})
		if len(got) != 1 {
			t.Errorf("%s: %d findings, want 1: %v", name, len(got), got)
		}
	}
	// a passthrough in another package, called from a file that does not import guard
	other := map[string]map[string]string{
		"p": {"def.go": vPassDef},
		"q": {"use.go": vNoGuard + "func f(s *p.S, ch chan int) { s.Go(\"x\", func() { defer close(ch) }) }\nfunc g(ch chan int) { p.Run(\"x\", func() { defer close(ch) }) }"},
	}
	if got := lintDirs(t, other); len(got) != 2 {
		t.Errorf("other package: %v", got)
	}
	clean := map[string]string{
		"done-closes":       "func f(s *S, ch chan int) { s.Go(\"x\", func() { work() }); close(ch) }",
		"defer-unlock":      "func f(s *S) { s.Go(\"x\", func() { defer s.mu.Unlock(); work() }) }",
		"waitgroup-go":      "func f(wg W, ch chan int) { wg.Go(func() { defer close(ch) }) }", // one argument: not the passthrough's arity
		"local-with-cancel": "func f(s *S) { s.Go(\"x\", func() { ctx, cancel := context.WithCancel(bg); defer cancel(); work(ctx) }) }",
	}
	for name, src := range clean {
		if got := lintDirs(t, map[string]map[string]string{"p": {"def.go": vPassDef, "use.go": vHead + src}}); len(got) != 0 {
			t.Errorf("%s: false positive %v", name, got)
		}
	}
	// the advice reaches the engineer
	got := lintDirs(t, map[string]map[string]string{"p": {"def.go": vPassDef, "use.go": vHead + caught["caller-hook"]}})
	if len(got) != 1 || !strings.Contains(got[0].msg, "must not be in a defer of a guarded body at all") || !strings.Contains(got[0].msg, "CallIsolated") {
		t.Errorf("message: %v", got)
	}
	// the definitions alone are clean (a passthrough passing its own parameter on)
	if got := lintDirs(t, map[string]map[string]string{"p": {"def.go": vPassDef}}); len(got) != 0 {
		t.Errorf("definitions: %v", got)
	}
	// the passthrough set itself
	ps := computePassthroughs(parseSources(t, map[string]string{"def.go": vPassDef}))
	for _, name := range []string{"Go", "Run", "Two", "Three"} {
		if len(ps[name]) != 1 {
			t.Errorf("passthrough %s: %v", name, ps[name])
		}
	}
}
