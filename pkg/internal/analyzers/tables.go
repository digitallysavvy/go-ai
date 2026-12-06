package analyzers

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// MinReason is the shortest reason a row may carry (contract F5).
const MinReason = 40

// verdicts each analyzer's table accepts.
var tableVerdicts = map[string][]string{
	"callerreach":   {"safe", "open", "exempt"},
	"terminaldefer": {"safe", "open"},
	"recovercensus": {"safe", "open"},
	"procstart":     {"na", "open"},
	"rootedcall":    {"safe", "open"},
	"godone":        {"safe", "open"},
	"isolated":      {"cold", "open"},
}

// Row is one table row.
type Row struct {
	Key, Verdict, Reason string
	Line                 int
	used                 bool
}

// Table is an analyzer's allow table, keyed by symbol.
type Table struct {
	File string // module-relative path (for messages)
	Rows map[string]*Row
}

// TableError is a malformed row.
type TableError struct {
	Line int
	Msg  string
}

// LoadTable reads dir/<name>.tsv. A missing file is an empty table.
func LoadTable(dir, name string) (*Table, []TableError) {
	t := &Table{File: "pkg/internal/analyzers/tables/" + name + ".tsv", Rows: map[string]*Row{}}
	if dir == "" {
		return t, nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, name+".tsv"))
	if err != nil {
		if os.IsNotExist(err) {
			return t, nil
		}
		return t, []TableError{{0, err.Error()}}
	}
	return t, t.parse(name, string(raw))
}

// ParseTable parses rows from text (tests).
func ParseTable(name, text string) (*Table, []TableError) {
	t := &Table{File: name + ".tsv", Rows: map[string]*Row{}}
	return t, t.parse(name, text)
}

func (t *Table) parse(name, raw string) []TableError {
	var errs []TableError
	ok := map[string]bool{}
	for _, v := range tableVerdicts[name] {
		ok[v] = true
	}
	for i, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		c := strings.Split(line, "\t")
		if len(c) != 3 {
			errs = append(errs, TableError{i + 1, "row needs key<TAB>verdict<TAB>reason: " + line})
			continue
		}
		if !ok[c[1]] {
			errs = append(errs, TableError{i + 1, "row " + c[0] + ": verdict " + c[1] + " is not one of " + strings.Join(tableVerdicts[name], ", ")})
			continue
		}
		if len(strings.TrimSpace(c[2])) < MinReason {
			errs = append(errs, TableError{i + 1, "row " + c[0] + ": the reason must be at least 40 characters (say why the analyzer's verdict does not apply)"})
			continue
		}
		if _, dup := t.Rows[c[0]]; dup {
			errs = append(errs, TableError{i + 1, "duplicate row " + c[0]})
			continue
		}
		t.Rows[c[0]] = &Row{Key: c[0], Verdict: c[1], Reason: c[2], Line: i + 1}
	}
	return errs
}

// Use returns the row for key and marks it needed.
func (t *Table) Use(key string) (*Row, bool) {
	r, ok := t.Rows[key]
	if ok {
		r.used = true
	}
	return r, ok
}

// Stale returns a finding for every row no current site needed.
func (t *Table) Stale(analyzer string) []Finding {
	var out []Finding
	for _, r := range t.Rows {
		if !r.used {
			out = append(out, Finding{Analyzer: analyzer, File: t.File, Line: r.Line, Key: r.Key,
				Message: "stale row " + r.Key + ": no current site needs it (the site is gone, renamed, guarded, or now computed safe): remove the row"})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Line < out[j].Line })
	return out
}
