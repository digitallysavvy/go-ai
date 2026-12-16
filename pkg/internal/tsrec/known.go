package tsrec

import (
	"bufio"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// KnownFile is the committed list of replay failures that are findings.
//
// Columns (tab separated, one header line): key, expected, actual, since.
// key is the case key; expected is what the TS test asserted (modifiers,
// matcher, expected values); actual is what Go produced (the mismatch text);
// since is the commit the failure was first listed on top of. The runner
// checks the list exactly (see CheckKnown). A fixture is never edited to make
// a listed failure go away, and a matcher is never relaxed.
const KnownFile = "known_failures.tsv"

// KnownFailure is one row of KnownFile.
type KnownFailure struct {
	Key, Expected, Actual, Since string
}

// LoadKnown reads KnownFile.
func LoadKnown() (map[string]KnownFailure, error) {
	f, err := os.Open(KnownFile)
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck
	m := map[string]KnownFailure{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<22)
	first := true
	for sc.Scan() {
		line := sc.Text()
		if first {
			first = false
			if line != "key\texpected\tactual\tsince" {
				return nil, fmt.Errorf("%s: unexpected header %q", KnownFile, line)
			}
			continue
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		c := strings.Split(line, "\t")
		if len(c) != 4 || c[0] == "" || c[3] == "" {
			return nil, fmt.Errorf("%s: malformed row %q", KnownFile, line)
		}
		if _, dup := m[c[0]]; dup {
			return nil, fmt.Errorf("%s: duplicate key %s", KnownFile, c[0])
		}
		m[c[0]] = KnownFailure{c[0], c[1], c[2], c[3]}
	}
	return m, sc.Err()
}

// FailureText joins the failures of a result into the expected and actual
// columns.
func FailureText(r Result) (expected, actual string) {
	var e, a []string
	for _, f := range r.Failures {
		e = append(e, f.Expected)
		a = append(a, f.Actual)
	}
	return strings.Join(e, " ; "), strings.Join(a, " ; ")
}

// CheckKnown judges the failed cases of a replay against KnownFile, exactly:
// a failed case that is not listed fails the test; a listed case that fails
// differently fails the test (the row must be reviewed); a listed case of
// this replay that no longer fails fails the test until the row is removed.
// Rows of keys that are not in rs belong to other replays and are ignored.
func CheckKnown(t *testing.T, rs []Result) {
	t.Helper()
	known, err := LoadKnown()
	if err != nil {
		t.Fatal(err)
	}
	if out := os.Getenv("TSREC_KNOWN_OUT"); out != "" {
		if f, err := os.OpenFile(out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			_, _ = fmt.Fprint(f, KnownRows(rs, "<since>"))
			f.Close() //nolint:errcheck
		}
	}
	for _, r := range rs {
		k, listed := known[r.Key]
		switch {
		case r.State == StateFailed && !listed:
			e, a := FailureText(r)
			t.Errorf("failure not in %s: key %s\n expected: %s\n actual:   %s\n note: %s", KnownFile, r.Key, e, a, r.Note)
		case r.State == StateFailed:
			e, a := FailureText(r)
			if e != k.Expected || a != k.Actual {
				t.Errorf("key %s fails differently from its row in %s (since %s)\n expected: %s\n   listed: %s\n actual:   %s\n   listed: %s", r.Key, KnownFile, k.Since, e, k.Expected, a, k.Actual)
			}
		case listed:
			t.Errorf("key %s is listed in %s (since %s) but is now %s: remove the row", r.Key, KnownFile, k.Since, r.State)
		}
	}
}

// KnownRows renders the failed results as KnownFile rows (sorted by key), for
// a developer to review and append; TSREC_KNOWN_OUT names the file written.
func KnownRows(rs []Result, since string) string {
	var failed []Result
	for _, r := range rs {
		if r.State == StateFailed {
			failed = append(failed, r)
		}
	}
	sort.Slice(failed, func(i, j int) bool { return failed[i].Key < failed[j].Key })
	var b strings.Builder
	for _, r := range failed {
		e, a := FailureText(r)
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\n", r.Key, e, a, since)
	}
	return b.String()
}
