package tsmap

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Statuses of a map row.
const (
	StatusCovered = "covered"
	StatusFixture = "covered-by-fixture"
	StatusNA      = "not-applicable"
	StatusMissing = "missing"
	// StatusConditional is covered by a test with a skip guarded only by
	// runtime.GOOS / runtime.GOARCH / testing.Short(); counted separately.
	StatusConditional = "covered-conditional"
	// StatusErrNotCompared is a replayed case that expects an error whose
	// wording the replay does not compare; it counts as missing for the gate.
	StatusErrNotCompared = "error-not-compared"
	MinReasonLength      = 20
)

// Row is one line of ts_cases.tsv (Status, Ref and How empty) or map.tsv.
type Row struct {
	Key        string
	Path       string
	ChainTitle string
	Kind       string // snapshot only
	LineNo     int    // snapshot only
	Flags      string // snapshot only, comma separated
	Each       int    // snapshot only
	Status     string // map only
	Ref        string // map only: Go reference, or the reason of a not-applicable row
	How        string // map only: how the row was filled
	Ref2       string // internal: the Go part of a fixture reference
	Xpkg       string // map only: why the Go reference is outside the Go directories of the TS package ("" when inside)
}

func esc(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "\t", `\t`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	s = strings.ReplaceAll(s, "\r", `\r`)
	return s
}

func unesc(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 't':
				b.WriteByte('\t')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			default:
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// RowsFromCases builds snapshot rows (sorted by path then source order) with
// unique chain titles and keys.
func RowsFromCases(cases []Case) []Row {
	var rows []Row
	for i := 0; i < len(cases); {
		j := i
		for j < len(cases) && cases[j].Path == cases[i].Path {
			j++
		}
		keys, cts := UniqueKeys(cases[i:j])
		for k, c := range cases[i:j] {
			rows = append(rows, Row{Key: keys[k], Path: c.Path, ChainTitle: cts[k], Kind: c.Kind,
				LineNo: c.Line, Flags: strings.Join(c.Flags, ","), Each: c.Each})
		}
		i = j
	}
	return rows
}

const snapshotHeader = "#tsmap ts_cases v1"

// EncodeSnapshot serialises rows as the committed extraction snapshot: a
// header with the pinned commit and the sha256 of the body, then one line per
// case (key, path, chain title, kind, line, flags, each-table size). The
// result is gzip-compressed.
func EncodeSnapshot(commit string, rows []Row) []byte {
	var body bytes.Buffer
	for _, r := range rows {
		fmt.Fprintf(&body, "%s\t%s\t%s\t%s\t%d\t%s\t%d\n", r.Key, esc(r.Path), esc(r.ChainTitle), r.Kind, r.LineNo, r.Flags, r.Each)
	}
	sum := sha256.Sum256(body.Bytes())
	var out bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&out, gzip.BestCompression)
	_, _ = fmt.Fprintf(zw, "%s\n#pin\t%s\n#sha256\t%s\n#cases\t%d\n", snapshotHeader, commit, hex.EncodeToString(sum[:]), len(rows))
	_, _ = zw.Write(body.Bytes())
	_ = zw.Close()
	return out.Bytes()
}

// Snapshot is a decoded ts_cases snapshot.
type Snapshot struct {
	Commit string
	Rows   []Row
}

// DecodeSnapshot parses a snapshot and verifies its body hash and count.
func DecodeSnapshot(data []byte) (*Snapshot, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		return nil, err
	}
	lines := bytes.SplitAfter(raw, []byte("\n"))
	if len(lines) < 4 || string(bytes.TrimSpace(lines[0])) != snapshotHeader {
		return nil, fmt.Errorf("bad snapshot header")
	}
	s := &Snapshot{}
	var wantSum string
	wantN := -1
	body := raw[len(lines[0])+len(lines[1])+len(lines[2])+len(lines[3]):]
	for _, l := range lines[1:4] {
		f := strings.Split(strings.TrimRight(string(l), "\n"), "\t")
		if len(f) != 2 {
			return nil, fmt.Errorf("bad snapshot header line %q", l)
		}
		switch f[0] {
		case "#pin":
			s.Commit = f[1]
		case "#sha256":
			wantSum = f[1]
		}
	}
	if f := strings.Split(strings.TrimRight(string(lines[3]), "\n"), "\t"); len(f) == 2 && f[0] == "#cases" {
		wantN, _ = strconv.Atoi(f[1])
	}
	sum := sha256.Sum256(body)
	if hex.EncodeToString(sum[:]) != wantSum {
		return nil, fmt.Errorf("snapshot body hash does not match its header")
	}
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) != 7 {
			return nil, fmt.Errorf("bad snapshot row %q", sc.Text())
		}
		ln, _ := strconv.Atoi(f[4])
		each, _ := strconv.Atoi(f[6])
		s.Rows = append(s.Rows, Row{Key: f[0], Path: unesc(f[1]), ChainTitle: unesc(f[2]), Kind: f[3], LineNo: ln, Flags: f[5], Each: each})
	}
	if wantN >= 0 && wantN != len(s.Rows) {
		return nil, fmt.Errorf("snapshot has %d rows, header says %d", len(s.Rows), wantN)
	}
	return s, sc.Err()
}

// MapHeader is the first line of every map file.
const MapHeader = "#key\tts_path\tchain_title\tstatus\tgo_ref\thow\txpkg"

// WriteMap writes rows (sorted by path, then key order given) as a map file.
func WriteMap(path string, rows []Row) error {
	var b bytes.Buffer
	b.WriteString(MapHeader + "\n")
	for _, r := range rows {
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.Key, esc(r.Path), esc(r.ChainTitle), r.Status, esc(r.Ref), r.How, esc(r.Xpkg))
	}
	return os.WriteFile(path, b.Bytes(), 0o644)
}

// ReadMap parses a map file.
func ReadMap(data []byte) ([]Row, error) {
	var rows []Row
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		ln := sc.Text()
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		f := strings.Split(ln, "\t")
		if len(f) != 7 {
			return nil, fmt.Errorf("bad map row %q", ln)
		}
		rows = append(rows, Row{Key: f[0], Path: unesc(f[1]), ChainTitle: unesc(f[2]), Status: f[3], Ref: unesc(f[4]), How: f[5], Xpkg: unesc(f[6])})
	}
	return rows, sc.Err()
}

// SortRows orders rows by path, then by their order in order (a key index).
func SortRows(rows []Row, order map[string]int) {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Path != rows[j].Path {
			return rows[i].Path < rows[j].Path
		}
		return order[rows[i].Key] < order[rows[j].Key]
	})
}

// File names of the committed data, relative to the package directory.
const (
	SnapshotFile = "ts_cases.tsv.gz"
	MapDirName   = "map"
	AllowFile    = "missing_allow.tsv"
	// VerifiedFile lists rows checked by hand: key, Go reference (with the test
	// name), note. build re-checks each like any other row.
	VerifiedFile = "verified_rows.tsv"
	// RepoEnv names the environment variable with the path of a TS checkout.
	RepoEnv = "TSMAP_TS_REPO"
)

// WriteMapDir writes the rows as map/<ts package>.tsv files (one per TS
// package, rows in the order given within a package).
func WriteMapDir(dir string, rows []Row) error {
	by := map[string][]Row{}
	for _, r := range rows {
		by[MapGroup(r.Path)] = append(by[MapGroup(r.Path)], r)
	}
	d := filepath.Join(dir, MapDirName)
	if err := os.MkdirAll(d, 0o755); err != nil {
		return err
	}
	for pkg, rs := range by {
		if err := WriteMap(filepath.Join(d, pkg+".tsv"), rs); err != nil {
			return err
		}
	}
	return nil
}

// LoadMapDir reads every map/*.tsv file.
func LoadMapDir(dir string) ([]Row, error) {
	files, _ := filepath.Glob(filepath.Join(dir, MapDirName, "*.tsv"))
	sort.Strings(files)
	var rows []Row
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		rs, err := ReadMap(b)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		rows = append(rows, rs...)
	}
	return rows, nil
}

// MapGroup names the map file of a TS test file: its package, and for the
// large packages/ai also the first directory under src (ai__generate-text),
// so that no map file approaches 1 MB.
func MapGroup(p string) string {
	pkg := TSPackage(p)
	if pkg == "ai" {
		rest := strings.TrimPrefix(p, "packages/ai/src/")
		if i := strings.IndexByte(rest, '/'); i > 0 && rest != p {
			return "ai__" + rest[:i]
		}
	}
	return pkg
}

// Line is the source line of the case, 0 when the row does not carry it.
func (r *Row) Line() int { return r.LineNo }
