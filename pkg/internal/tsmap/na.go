package tsmap

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Reason codes of a not-applicable row.
//
//	js-runtime            behaviour of the JavaScript runtime itself
//	type-level            a TS type-level or compile-time check Go does not have
//	ts-only-api           a TS API, adapter or library Go does not port
//	framework-ui          browser / client-framework code
//	no-go-counterpart     code with no Go counterpart, documented at a repo path
//	documented-difference a difference listed in known-differences.mdx
//
// Where a not-applicable row comes from. There are exactly two sources, both
// committed tables a reviewer reads in the diff:
//
//   - na_paths.tsv: a TS path glob, a reason code, the docs anchor or Go file
//     that documents the area, base names excepted, and a reason. The checker
//     only verifies that the anchor or file exists (and that the row's path
//     matches the glob).
//   - na_cases.tsv: one line per case (key, code, one-sentence reason).
//
// Whether a case really is not applicable is established by hand samples, not
// by this checker (doc.go gives the measured numbers). A reason that is a
// coverage claim (IsCoverageClaim) is refused by ValidateTables: the row is
// missing until a directive exists.
var ReasonCodes = []string{"js-runtime", "type-level", "ts-only-api", "framework-ui", "no-go-counterpart", "documented-difference"}

// CoverageClaimRe matches a reason that claims coverage ("covered by the unit
// tests", "tested in ...", "verified at ..."): that is not a reason a case is
// not applicable. ValidateTables refuses such a reason in na_cases.tsv and
// na_paths.tsv.
var CoverageClaimRe = regexp.MustCompile(`(?i)\b((covered|tested|asserted|exercised|verified)\s+(by|in|at)|already has an? tests?|tests? covers?|ported to go as|(checked|covered) elsewhere)\b`)

var negatedRe = regexp.MustCompile(`(?i)\b(not|never|cannot be|can not be|isn't|aren't)\s*$`)

// IsCoverageClaim reports a reason that matches CoverageClaimRe and is not
// negated ("is not tested by ..."). It catches common phrasings only.
func IsCoverageClaim(reason string) bool {
	for _, m := range CoverageClaimRe.FindAllStringIndex(reason, -1) {
		if !negatedRe.MatchString(reason[:m[0]]) {
			return true
		}
	}
	return false
}

const docsDir = "docs/08-migration-guides"

// NA table file names, in the package directory.
const (
	NaPathsFile = "na_paths.tsv"
	NaCasesFile = "na_cases.tsv"
)

// NaPath is a row of na_paths.tsv.
type NaPath struct {
	Glob, Code, Source, Reason string
	Except                     map[string]bool
	re                         *regexp.Regexp
}

// NaTables are the two tables.
type NaTables struct {
	Paths []NaPath
	Cases map[string][2]string // key -> code, reason
}

func globRegexp(g string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(g); i++ {
		switch {
		case strings.HasPrefix(g[i:], "**"):
			b.WriteString(".*")
			i++
		case g[i] == '*':
			b.WriteString("[^/]*")
		default:
			b.WriteString(regexp.QuoteMeta(string(g[i])))
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}

// ReadNaTables parses na_paths.tsv and na_cases.tsv contents.
func ReadNaTables(paths, cases []byte) (*NaTables, error) {
	t := &NaTables{Cases: map[string][2]string{}}
	for _, ln := range strings.Split(string(paths), "\n") {
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		f := strings.Split(ln, "\t")
		if len(f) != 5 {
			return nil, fmt.Errorf("bad na_paths row %q", ln)
		}
		p := NaPath{Glob: f[0], Code: f[1], Source: f[2], Reason: f[4], Except: map[string]bool{}}
		for _, e := range strings.Split(f[3], ",") {
			if e != "" {
				p.Except[e] = true
			}
		}
		p.re = globRegexp(p.Glob)
		t.Paths = append(t.Paths, p)
	}
	for _, ln := range strings.Split(string(cases), "\n") {
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		f := strings.Split(ln, "\t")
		if len(f) != 3 {
			return nil, fmt.Errorf("bad na_cases row %q", ln)
		}
		if _, dup := t.Cases[f[0]]; dup {
			return nil, fmt.Errorf("duplicate na_cases key %s", f[0])
		}
		t.Cases[f[0]] = [2]string{f[1], f[2]}
	}
	return t, nil
}

// LoadNaTables reads the two tables from the package directory.
func LoadNaTables(dir string) (*NaTables, error) {
	p, err := os.ReadFile(filepath.Join(dir, NaPathsFile))
	if err != nil {
		return nil, err
	}
	c, err := os.ReadFile(filepath.Join(dir, NaCasesFile))
	if err != nil {
		return nil, err
	}
	return ReadNaTables(p, c)
}

// PathRule returns the na_paths row whose glob matches a TS path, or nil.
func (t *NaTables) PathRule(tsPath string) *NaPath {
	if t == nil {
		return nil
	}
	base := tsPath[strings.LastIndex(tsPath, "/")+1:]
	for i := range t.Paths {
		if t.Paths[i].re.MatchString(tsPath) && !t.Paths[i].Except[base] {
			return &t.Paths[i]
		}
	}
	return nil
}

// PathReason is the reason text a path rule gives its rows: "<code>:<source> <reason>".
func (p *NaPath) PathReason() string { return p.Code + ":" + p.Source + " " + p.Reason }

// CaseReason is the reason text of an na_cases row: "<code> <reason>".
func CaseReason(code, reason string) string { return code + " " + reason }

func knownCode(c string) bool {
	for _, k := range ReasonCodes {
		if k == c {
			return true
		}
	}
	return false
}

// checkSource verifies that a docs anchor ("<slug>" of known-differences.mdx or
// "<file>.mdx#<slug>") or a repo file exists.
func checkSource(root, src string) error {
	if !strings.HasSuffix(strings.SplitN(src, "#", 2)[0], ".mdx") && strings.Contains(src, "/") {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(src))); err != nil {
			return fmt.Errorf("source %s: no such file", src)
		}
		return nil
	}
	file, slug := "known-differences.mdx", src
	if f, s, ok := strings.Cut(src, "#"); ok {
		file, slug = f, s
	}
	b, err := os.ReadFile(filepath.Join(root, docsDir, file))
	if err != nil {
		return fmt.Errorf("source %s: %v", src, err)
	}
	for _, m := range headingRe.FindAllStringSubmatch(string(b), -1) {
		if Slug(m[1]) == slug {
			return nil
		}
	}
	return fmt.Errorf("source %s: no such heading in %s/%s", src, docsDir, file)
}

var (
	headingRe  = regexp.MustCompile(`(?m)^#{1,6}\s+(.*?)\s*$`)
	explicitID = regexp.MustCompile(`\{#([^}]+)\}\s*$`)
)

// Slug is the anchor of a Markdown heading (GitHub style, or an explicit {#id}).
func Slug(h string) string {
	if m := explicitID.FindStringSubmatch(h); m != nil {
		return m[1]
	}
	var b strings.Builder
	for _, r := range strings.ToLower(h) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	return b.String()
}

// ValidateTables checks the tables themselves: known codes, existing sources,
// reasons of at least MinReasonLength characters.
func ValidateTables(root string, t *NaTables) []string {
	var out []string
	for _, p := range t.Paths {
		if !knownCode(p.Code) {
			out = append(out, fmt.Sprintf("%s: unknown reason code %q", p.Glob, p.Code))
		}
		if err := checkSource(root, p.Source); err != nil {
			out = append(out, fmt.Sprintf("%s: %v", p.Glob, err))
		}
		if len(p.Reason) < MinReasonLength {
			out = append(out, fmt.Sprintf("%s: reason shorter than %d characters", p.Glob, MinReasonLength))
		}
		if IsCoverageClaim(p.Reason) {
			out = append(out, fmt.Sprintf("%s: the reason is a coverage claim, not a reason (%s): remove the row; a case that is covered gets a // TS: directive", p.Glob, CoverageClaimRe))
		}
	}
	for k, c := range t.Cases {
		if !knownCode(c[0]) {
			out = append(out, fmt.Sprintf("%s: unknown reason code %q", k, c[0]))
		}
		if len(c[1]) < MinReasonLength {
			out = append(out, fmt.Sprintf("%s: reason shorter than %d characters", k, MinReasonLength))
		}
		if IsCoverageClaim(c[1]) {
			out = append(out, fmt.Sprintf("%s: the reason is a coverage claim, not a reason (%s): remove the row; a case that is covered gets a // TS: directive", k, CoverageClaimRe))
		}
	}
	return out
}

// ValidateRow checks a not-applicable map row against the tables: a path row
// must match a na_paths glob with the same code and source, a case row must be
// in na_cases with the same code.
func ValidateRow(t *NaTables, r Row) error {
	if t == nil {
		return fmt.Errorf("no not-applicable tables")
	}
	switch r.How {
	case HowPath:
		p := t.PathRule(r.Path)
		if p == nil {
			return fmt.Errorf("no na_paths row matches %s", r.Path)
		}
		if r.Ref != p.PathReason() {
			return fmt.Errorf("the reason differs from its na_paths row (%s)", p.Glob)
		}
	case HowNaCase:
		c, ok := t.Cases[r.Key]
		if !ok {
			return fmt.Errorf("the case is not in %s", NaCasesFile)
		}
		if r.Ref != CaseReason(c[0], c[1]) {
			return fmt.Errorf("the reason differs from its %s row", NaCasesFile)
		}
	default:
		return fmt.Errorf("a not-applicable row must come from %s or %s (how=%q)", NaPathsFile, NaCasesFile, r.How)
	}
	return nil
}
