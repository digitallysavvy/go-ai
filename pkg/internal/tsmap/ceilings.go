package tsmap

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// This file once held per-package ceilings (round 2). The backlog is now
// protected by two append-only tables that live where `cichecks appendonly`
// already protects tables against the merge base:
//
//	pkg/internal/registrylint/tsmap_ledger.tsv       key of every settled case
//	pkg/internal/registrylint/tsmap_known_cases.tsv  key of every TS case seen
//
// A pull request may add rows to them but not remove or change a row without a
// commit saying "Spec-Change(<file>): <reason>". So a settled case cannot go
// back to missing, and a case cannot disappear from the snapshot, in the
// default CI run, without a reviewed, named exception.
const (
	LedgerPath = "pkg/internal/registrylint/tsmap_ledger.tsv"
	KnownPath  = "pkg/internal/registrylint/tsmap_known_cases.tsv"
)

// ReadKeys reads a key table: the first column of each non-comment line.
func ReadKeys(data []byte) (map[string]bool, error) {
	out := map[string]bool{}
	for _, ln := range strings.Split(string(data), "\n") {
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		k, _, _ := strings.Cut(ln, "\t")
		if len(k) != 12 {
			return nil, fmt.Errorf("bad key row %q", ln)
		}
		if out[k] {
			return nil, fmt.Errorf("duplicate key %s", k)
		}
		out[k] = true
	}
	return out, nil
}

// AppendKeys appends the keys of want that the table at path lacks (it never
// removes a row) and returns how many it added.
func AppendKeys(path, header string, want []string) (int, error) {
	have := map[string]bool{}
	var body []byte
	if b, err := os.ReadFile(path); err == nil {
		body = b
		if have, err = ReadKeys(b); err != nil {
			return 0, err
		}
	} else if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return 0, err
	} else {
		body = []byte(header + "\n")
	}
	sort.Strings(want)
	n := 0
	var b strings.Builder
	b.Write(body)
	for _, k := range want {
		if !have[k] {
			b.WriteString(k + "\n")
			n++
		}
	}
	return n, os.WriteFile(path, []byte(b.String()), 0o644)
}
