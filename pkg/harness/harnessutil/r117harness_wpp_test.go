package harnessutil

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Round 117 harness: executable specs for the pure decision functions of
// write_protected_path.go (the mutation target's survivors on a host without a
// case-sensitive volume: the identity branches were reached only by the Linux
// case-variant tests).

func r117wppASCII(s string) bool {
	for _, r := range s {
		if r >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// verdict of one segment pair by the documented rules.
func r117wppSegment(ps, cs string, pid, cid writeProtectionIdentity, pok, cok, haveMap bool) string {
	switch {
	case ps == cs:
		return "same"
	case haveMap && (!pok || !cok):
		return "maybe" // not inspectable: fails closed
	case haveMap && pid.exists && cid.exists:
		if pid.id == cid.id {
			return "same"
		}
		return "mismatch"
	case r117wppASCII(ps) && r117wppASCII(cs) && strings.EqualFold(ps, cs) == false:
		return "mismatch"
	}
	return "maybe"
}

func TestR117harnessIsInsideWriteProtectionPathSpec(t *testing.T) {
	names := []string{"a", "A", "b", "é", "É"}
	var paths [][]string
	var gen func(prefix []string)
	gen = func(prefix []string) {
		if len(prefix) > 0 {
			paths = append(paths, append([]string(nil), prefix...))
		}
		if len(prefix) == 3 {
			return
		}
		for _, n := range names {
			gen(append(append([]string(nil), prefix...), n))
		}
	}
	gen(nil)
	join := func(s []string) string { return "/" + strings.Join(s, "/") }
	prefixKey := func(s []string, i int) string { return "/" + strings.Join(s[:i+1], "/") }
	idStates := []struct {
		present, exists bool
		id              string
	}{{false, false, ""}, {true, false, ""}, {true, true, "1"}, {true, true, "2"}}
	cases := 0
	for _, p := range paths {
		for _, c := range paths {
			// identity maps over the differing positions: every (present,
			// exists, id) state for the parent prefix and the candidate prefix at
			// the first differing segment, the others fixed to equal identities
			first := -1
			for i := range p {
				if i < len(c) && p[i] != c[i] {
					first = i
					break
				}
			}
			var combos [][2]int
			if first < 0 {
				combos = [][2]int{{2, 2}}
			} else {
				for a := range idStates {
					for b := range idStates {
						combos = append(combos, [2]int{a, b})
					}
				}
			}
			for _, cb := range combos {
				for _, haveMap := range []bool{false, true} {
					var ids writeProtectionIdentities
					if haveMap {
						ids = writeProtectionIdentities{}
						if first >= 0 {
							if s := idStates[cb[0]]; s.present {
								ids[prefixKey(p, first)] = writeProtectionIdentity{exists: s.exists, id: s.id}
							}
							if s := idStates[cb[1]]; s.present {
								ids[prefixKey(c, first)] = writeProtectionIdentity{exists: s.exists, id: s.id}
							}
						}
						// every other differing position: identical identities, so the
						// first difference decides
						for i := range p {
							if i != first && i < len(c) && p[i] != c[i] {
								ids[prefixKey(p, i)] = writeProtectionIdentity{exists: true, id: "z"}
								ids[prefixKey(c, i)] = writeProtectionIdentity{exists: true, id: "z"}
							}
						}
					}
					want := len(p) <= len(c)
					if want {
					loop:
						for i := range p {
							var pid, cid writeProtectionIdentity
							var pok, cok bool
							if haveMap {
								pid, pok = ids[prefixKey(p, i)]
								cid, cok = ids[prefixKey(c, i)]
							}
							switch r117wppSegment(p[i], c[i], pid, cid, pok, cok, haveMap) {
							case "mismatch":
								want = false
								break loop
							}
						}
					}
					got := isInsideWriteProtectionPath(join(p), join(c), ids)
					cases++
					if got != want {
						t.Fatalf("inside(%s, %s, %v) = %v, want %v", join(p), join(c), ids, got, want)
					}
				}
			}
		}
	}
	t.Logf("%d (parent, candidate, identities) cases", cases)
}

func TestR117harnessAsciiFoldInsideSpec(t *testing.T) {
	// "\u212a" is the Kelvin sign: not ASCII, but its lower case is "k"; DEL
	// (0x7f) is ASCII; a lone 0x80 byte is not.
	names := []string{"a", "A", "é", "ß", "k", "K", "\u212a", "\x7f", "\x80"}
	var paths [][]string
	var gen func(prefix []string)
	gen = func(prefix []string) {
		if len(prefix) > 0 {
			paths = append(paths, append([]string(nil), prefix...))
		}
		if len(prefix) == 3 {
			return
		}
		for _, n := range names {
			gen(append(append([]string(nil), prefix...), n))
		}
	}
	gen(nil)
	for _, p := range paths {
		for _, c := range paths {
			want := len(p) <= len(c)
			for i := 0; want && i < len(p); i++ {
				if p[i] != c[i] && (!r117wppASCII(p[i]) || !r117wppASCII(c[i]) || !strings.EqualFold(p[i], c[i])) {
					want = false
				}
			}
			ps, cs := "/"+strings.Join(p, "/"), "/"+strings.Join(c, "/")
			if got := asciiFoldInside(ps, cs); got != want {
				t.Fatalf("asciiFoldInside(%s, %s) = %v, want %v", ps, cs, got, want)
			}
		}
	}
}

func TestR117harnessIsASCIISegmentSpec(t *testing.T) {
	for in, want := range map[string]bool{"": true, "a": true, "\x7f": true, "a\x7f": true, "\x80": false, "\xff": false, "é": false, "\u212a": false, "a\x00": true} {
		if got := isASCIISegment(in); got != want {
			t.Errorf("isASCIISegment(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestR117harnessAssertWriteProtectedPathEntriesSpec(t *testing.T) {
	pieces := []string{"", "/", ".", "..", "a", "a/b", "a//b", "a/./b", "../a", "/a", "a/", "a/..", "..a", ".a", "a.", "...", "a/ ", " "}
	valid := func(e string) bool {
		if e == "" || strings.HasPrefix(e, "/") {
			return false
		}
		for _, seg := range strings.Split(e, "/") {
			if seg == "" || seg == "." || seg == ".." {
				return false
			}
		}
		return true
	}
	for _, a := range pieces {
		for _, b := range pieces {
			for _, sep := range []string{"", "/"} {
				e := a + sep + b
				err := AssertWriteProtectedPathEntries([]string{e})
				if (err == nil) != valid(e) {
					t.Fatalf("entry %q: error %v, valid %v", e, err, valid(e))
				}
				// one bad entry anywhere in the list is the list's error
				if err2 := AssertWriteProtectedPathEntries([]string{"ok", e, "fine/er"}); (err2 == nil) != valid(e) {
					t.Fatalf("list with %q: %v", e, err2)
				}
			}
		}
	}
	if err := AssertWriteProtectedPathEntries(nil); err != nil {
		t.Fatal(err)
	}
	_ = fmt.Sprint
}

// ---- the decision over scripted sandbox output ----
//
// The decision's Go side (isSandboxWriteProtected) reads records the shell
// script prints. These cells feed it scripted records, one rule per cell, so
// each branch of the record handling has a case that changes the verdict (the
// survivors of the 128-mutant run, which had only the tests that run the real
// script on a case-insensitive macOS volume).

type r117wppScript struct {
	providerutils.SandboxSession
	mu      sync.Mutex
	outputs []providerutils.SandboxRunResult
	calls   int
}

func (s *r117wppScript) Run(context.Context, providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.calls > len(s.outputs) {
		return providerutils.SandboxRunResult{ExitCode: 1}, nil
	}
	return s.outputs[s.calls-1], nil
}

func r117wppB64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func r117wppOut(lines ...string) providerutils.SandboxRunResult {
	if len(lines) == 0 {
		return providerutils.SandboxRunResult{Stdout: "E\n"}
	}
	return providerutils.SandboxRunResult{Stdout: strings.Join(lines, "\n") + "\nE\n"}
}

// base records for work dir /w, protected entry "p", one target /w/t.
func r117wppBase(rootFlags, target, identity string, extra ...string) providerutils.SandboxRunResult {
	lines := []string{"W " + r117wppB64("/w"), "P " + rootFlags + " " + r117wppB64("/w/p"), "T " + target + " " + r117wppB64("/w/t")}
	lines = append(lines, "I 1 1 10 "+r117wppB64("/w/p"))
	if identity != "" {
		lines = append(lines, identity)
	}
	return r117wppOut(append(lines, extra...)...)
}

func r117wppDecide(t *testing.T, reject bool, paths []string, outs ...providerutils.SandboxRunResult) (bool, int) {
	t.Helper()
	sb := &r117wppScript{outputs: outs}
	got, err := IsSandboxWriteProtectedPath(context.Background(), IsSandboxWriteProtectedPathOptions{
		Sandbox: sb, WorkDir: "/w", Paths: paths, WriteProtectedPaths: []string{"p"}, RejectSymlinkComponents: reject,
	})
	if err != nil {
		t.Fatal(err)
	}
	return got, sb.calls
}

func TestR117harnessDecisionOverScriptedRecords(t *testing.T) {
	idT := "I 1 1 11 " + r117wppB64("/w/t")
	cases := []struct {
		name    string
		reject  bool
		paths   []string
		outs    []providerutils.SandboxRunResult
		want    bool
		calls   int
		comment string
	}{
		{"baseline: nothing protected exists", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppBase("0 0", "0", idT)}, false, 1, ""},
		{"first run failed", false, []string{"/w/t"}, nil, true, 1, "450"},
		{"no work dir record", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppOut("P 0 0 "+r117wppB64("/w/p"), "T 0 "+r117wppB64("/w/t"), idT, "I 1 1 10 "+r117wppB64("/w/p"), "I 1 1 1 "+r117wppB64("/w"), "I 1 1 2 "+r117wppB64("/p"))}, true, 1, "469"},
		{"a root record missing", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppOut("W "+r117wppB64("/w"), "T 0 "+r117wppB64("/w/t"), idT, "I 1 1 10 "+r117wppB64("/w/p"))}, true, 1, "469"},
		{"a target record missing", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppOut("W "+r117wppB64("/w"), "P 0 0 "+r117wppB64("/w/p"), idT)}, true, 1, "469"},
		{"an extra target record", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppOut("W "+r117wppB64("/w"), "P 0 0 "+r117wppB64("/w/p"), "T 0 "+r117wppB64("/w/t"), "T 0 "+r117wppB64("/w/t"), idT)}, true, 1, "469"},
		{"a hard-linked target while a protected path exists", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppBase("1 0", "1", idT)}, true, 1, "481"},
		{"a hard-linked target while none exists", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppBase("0 0", "1", idT)}, false, 1, "481"},
		{"an X record", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppBase("0 0", "0", idT, "X")}, true, 1, "494"},
		{"the same path with two identities", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppBase("0 0", "0", idT, "I 1 1 12 "+r117wppB64("/w/t"))}, true, 1, "505"},
		{"the same path with the same identity twice", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppBase("0 0", "0", "I 1 1 11 "+r117wppB64("/w/t"), "I 1 1 11 "+r117wppB64("/w/t"))}, false, 1, "505"},
		{"scan count at the limit", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppBase("0 0", "0", idT, "C 2000")}, false, 1, "514/520"},
		{"scan count over the limit", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppBase("0 0", "0", idT, "C 2001")}, true, 1, "514"},
		{"two counts summing over the limit", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppBase("0 0", "0", idT, "C 1000", "C 1001")}, true, 1, "520"},
		{"two counts summing to the limit", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppBase("0 0", "0", idT, "C 1000", "C 1000")}, false, 1, "520"},
		{"a count that does not parse", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppBase("0 0", "0", idT, "C 99999999999999999999")}, true, 1, "514"},
		{"a symlink record scanned already (root flag 1)", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppBase("0 1", "0", idT, "S 1 "+r117wppB64("/w/p"))}, false, 1, "481/530"},
		{"a symlink record inside the work dir, not scanned: one more run", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppBase("0 0", "0", idT, "S 1 "+r117wppB64("/w/p")), r117wppOut()}, false, 2, "481/530"},
		{"a symlink record that is not a directory: no more run", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppBase("0 0", "0", idT, "S 0 "+r117wppB64("/w/p"))}, false, 1, "530"},
		{"a symlink record outside the work dir: no more run", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppBase("0 0", "0", idT, "S 1 "+r117wppB64("/other"), "I 1 1 1 "+r117wppB64("/w"), "I 1 1 2 "+r117wppB64("/other"))}, false, 1, "530"},
		{"the next scan failed", false, []string{"/w/t"}, []providerutils.SandboxRunResult{r117wppBase("0 0", "0", idT, "S 1 "+r117wppB64("/w/p")), {ExitCode: 1}}, true, 2, "545"},
		{"same directory by identity under a different spelling", false, []string{"/w/T/x"}, []providerutils.SandboxRunResult{r117wppOut("W "+r117wppB64("/w"), "P 1 0 "+r117wppB64("/w/p"), "T 0 "+r117wppB64("/w/T/x"), "I 1 5 9 "+r117wppB64("/w/p"), "I 1 5 9 "+r117wppB64("/w/T"), "I 0 0 0 "+r117wppB64("/w/T/x"))}, true, 1, "501"},
		{"different directory by identity under a different spelling", false, []string{"/w/T/x"}, []providerutils.SandboxRunResult{r117wppOut("W "+r117wppB64("/w"), "P 0 0 "+r117wppB64("/w/p"), "T 0 "+r117wppB64("/w/T/x"), "I 1 5 9 "+r117wppB64("/w/p"), "I 1 5 8 "+r117wppB64("/w/T"), "I 0 0 0 "+r117wppB64("/w/T/x"))}, false, 1, "501"},
		{"symlink components: a case-folded protected directory asks without running", true, []string{"/w/P/x"}, nil, true, 0, "400"},
		{"symlink components: the reverse fold (target a parent of the protected one)", true, []string{"/W"}, nil, true, 0, "400"},
		{"symlink components: not below the work dir", true, []string{"/elsewhere/x"}, nil, true, 0, "652/663"},
	}
	for _, c := range cases {
		got, calls := r117wppDecide(t, c.reject, c.paths, c.outs...)
		if got != c.want || calls != c.calls {
			t.Errorf("%s [%s]: protected=%v calls=%d, want %v / %d", c.name, c.comment, got, calls, c.want, c.calls)
		}
	}
}

func TestR117harnessRecordFramingAndDecoding(t *testing.T) {
	good := r117wppBase("0 0", "0", "I 1 1 11 "+r117wppB64("/w/t"))
	if got, _ := r117wppDecide(t, false, []string{"/w/t"}, good); got {
		t.Fatal("baseline protected")
	}
	bad := []struct{ name, line string }{
		{"empty path field", "W "},
		{"base64 with a bad character", "W !!!!"},
		{"base64 of invalid UTF-8", "W " + base64.StdEncoding.EncodeToString([]byte{0xff, 0xfe})},
		{"base64 with bad padding", "W L3c"},
		{"a relative path", "W " + r117wppB64("w")},
	}
	for _, b := range bad {
		out := r117wppOut(b.line, "P 0 0 "+r117wppB64("/w/p"), "T 0 "+r117wppB64("/w/t"), "I 1 1 10 "+r117wppB64("/w/p"), "I 1 1 11 "+r117wppB64("/w/t"))
		if got, _ := r117wppDecide(t, false, []string{"/w/t"}, out); !got {
			t.Errorf("%s: accepted", b.name)
		}
	}
	// a BOM in front of a valid path is dropped
	bom := r117wppOut("W "+r117wppB64(string(rune(0xfeff))+"/w"), "P 0 0 "+r117wppB64("/w/p"), "T 0 "+r117wppB64("/w/t"), "I 1 1 10 "+r117wppB64("/w/p"), "I 1 1 11 "+r117wppB64("/w/t"))
	if got, _ := r117wppDecide(t, false, []string{"/w/t"}, bom); got {
		t.Error("a path with a byte order mark was refused")
	}
	if p, ok := decodeWriteProtectionPath(""); ok || p != "" {
		t.Error("empty encoded path accepted")
	}
	if _, ok := decodeWriteProtectionPath("!!!!"); ok {
		t.Error("bad base64 accepted")
	}
	if _, ok := decodeWriteProtectionPath(base64.StdEncoding.EncodeToString([]byte{0xff})); ok {
		t.Error("invalid UTF-8 accepted")
	}
}

func TestR117harnessSymlinkComponentProbesSpec(t *testing.T) {
	cases := []struct {
		work    string
		targets []string
		probes  []string
		ok      bool
	}{
		{"/w", []string{"/w/a/b"}, []string{"/w/a", "/w/a/b"}, true},
		{"/w/", []string{"/w/a"}, []string{"/w/a"}, true},
		{"/w", []string{"/w"}, nil, true},
		{"/w", []string{"/w/a", "/w/a/b", "/w/c"}, []string{"/w/a", "/w/a/b", "/w/c"}, true},
		{"/", []string{"/a/b"}, []string{"/a", "/a/b"}, true},
		{"/", []string{"/"}, nil, true},
		{"w", []string{"/w/a"}, nil, false},
		{"w", []string{"w/a"}, nil, false}, // a relative work dir is refused even when the target agrees with it
		{"", []string{"a"}, nil, false},
		{"/w", []string{"/x/a"}, nil, false},
		{"/w", []string{"/wx/a"}, nil, false},
		{"/w", []string{"/w/a/../b"}, nil, false},
		{"/w", []string{"/w/./a"}, nil, false},
	}
	for _, c := range cases {
		probes, ok := symlinkComponentProbes(c.work, c.targets)
		if ok != c.ok || (ok && strings.Join(probes, ",") != strings.Join(c.probes, ",")) {
			t.Errorf("symlinkComponentProbes(%q, %v) = %v, %v; want %v, %v", c.work, c.targets, probes, ok, c.probes, c.ok)
		}
	}
	for in, want := range map[string]string{"": "/", "/": "/", "//": "/", "/a": "/a", "/a/": "/a", "/a//": "/a", "a": "a"} {
		if got := withoutTrailingSlashes(in); got != want {
			t.Errorf("withoutTrailingSlashes(%q) = %q, want %q", in, got, want)
		}
	}
}
