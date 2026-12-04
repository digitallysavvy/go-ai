package harnessutil

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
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
	names := []string{"a", "A", "b", "é", "É", "ß"}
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
