// Command tsmapgen builds the TS-to-Go test map. It must run from the module
// root.
//
//	TSMAP_TS_REPO=<ai checkout> go run ./pkg/internal/tsmap/cmd/tsmapgen extract
//	      writes ts_cases.tsv.gz, the extraction snapshot at the pinned commit
//	go run ./pkg/internal/tsmap/cmd/tsmapgen build [-old <coverage.md>]
//	      reads the snapshot and fills map/*.tsv mechanically (rows marked
//	      verified-by-read are kept as they are)
//	TSMAP_TS_REPO=<ai checkout> go run ./pkg/internal/tsmap/cmd/tsmapgen crosscheck
//	      compares the extractor's per-file count with a plain grep count
//	TSMAP_TS_REPO=<ai checkout> go run ./pkg/internal/tsmap/cmd/tsmapgen show <ts test file>
//	      prints the extractor's cases of one file at the pinned commit
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsmap"
)

// dir is the package directory, relative to the module root.
var dir = "pkg/internal/tsmap"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: tsmapgen extract|build|crosscheck|show")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "extract":
		err = extract()
	case "build":
		err = build(os.Args[2:])
	case "crosscheck":
		err = crosscheck()
	case "allow-init":
		err = allowInit(len(os.Args) > 2 && os.Args[2] == "-force")
	case "eval":
		err = evalSample(os.Args[2])
	case "replaystats":
		err = replaystats()
	case "why":
		err = why(os.Args[2], os.Args[3])
	case "oldstats":
		err = oldstats(os.Args[2])
	case "show":
		err = show(os.Args[2])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "tsmapgen:", err)
		os.Exit(1)
	}
}

func source() (*tsmap.GitSource, error) {
	repo := os.Getenv(tsmap.RepoEnv)
	if repo == "" {
		return nil, fmt.Errorf("set %s to the TS checkout", tsmap.RepoEnv)
	}
	return tsmap.NewGitSource(repo, tsmap.PinnedCommit)
}

func extract() error {
	g, err := source()
	if err != nil {
		return err
	}
	cases, files, err := tsmap.ExtractAll(g)
	if err != nil {
		return err
	}
	rows := tsmap.RowsFromCases(cases)
	fmt.Printf("%d test files, %d cases\n", len(files), len(rows))
	enc := tsmap.EncodeSnapshot(tsmap.PinnedCommit, rows)
	if err := os.WriteFile(filepath.Join(dir, tsmap.SnapshotFile), enc, 0o644); err != nil {
		return err
	}
	sum := sha256.Sum256(enc)
	fmt.Printf("review the snapshot diff, then set in snapshot_pin.go:\n\tSnapshotSHA256 = %q\n\tSnapshotCases  = %d\n", hex.EncodeToString(sum[:]), len(rows))
	return nil
}

func build(args []string) error {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	oldPath := fs.String("old", "", "old coverage report (Appendix A rows) to reuse")
	_ = fs.Parse(args)
	b, err := os.ReadFile(filepath.Join(dir, tsmap.SnapshotFile))
	if err != nil {
		return err
	}
	snap, err := tsmap.DecodeSnapshot(b)
	if err != nil {
		return err
	}
	var old []tsmap.OldRow
	if *oldPath != "" {
		b, err := os.ReadFile(*oldPath)
		if err != nil {
			return err
		}
		old = tsmap.ReadOldMap(b)
	}
	recs, err := tsmap.ReadRecordings("pkg/providers/testdata/tswire")
	if err != nil {
		return err
	}
	wire, err := tsmap.WireSuites(".")
	if err != nil {
		return err
	}
	rows, err := tsmap.Build(tsmap.BuildInput{Rows: snap.Rows, GoRoot: ".", Recordings: recs, Wire: wire, Old: old})
	if err != nil {
		return err
	}
	kept, _ := tsmap.LoadMapDir(dir)
	hand := map[string]tsmap.Row{}
	for _, r := range kept {
		if r.How == tsmap.HowVerified {
			hand[r.Key] = r
		}
	}
	for i := range rows {
		if h, ok := hand[rows[i].Key]; ok {
			rows[i] = h
		}
	}
	return tsmap.WriteMapDir(dir, rows)
}

func crosscheck() error {
	g, err := source()
	if err != nil {
		return err
	}
	all, _ := g.Files()
	var files []string
	for _, p := range all {
		if tsmap.IsTestFile(p) {
			files = append(files, p)
		}
	}
	texts, err := g.ReadMany(files)
	if err != nil {
		return err
	}
	total, grep := 0, 0
	var diffs []string
	for _, p := range files {
		c := tsmap.ExtractFile(p, texts[p])
		gc := tsmap.GrepCount(texts[p])
		total += len(c)
		grep += gc
		if len(c) != gc {
			diffs = append(diffs, fmt.Sprintf("%s\textractor=%d grep=%d\t%s", p, len(c), gc, tsmap.ExplainDiff(texts[p], c)))
		}
	}
	sort.Strings(diffs)
	fmt.Printf("files=%d extractor=%d grep=%d differing files=%d\n", len(files), total, grep, len(diffs))
	fmt.Println(strings.Join(diffs, "\n"))
	return nil
}

// allowInit writes missing_allow.tsv from the rows that are missing now. The
// allow list is append-free from then on: rows are only removed, by covering
// them.
func allowInit(force bool) error {
	if _, err := os.Stat(filepath.Join(dir, tsmap.AllowFile)); err == nil && !force {
		return fmt.Errorf("%s exists: it only shrinks; pass -force to rewrite it from the current map", tsmap.AllowFile)
	}
	rows, err := tsmap.LoadMapDir(dir)
	if err != nil {
		return err
	}
	var missing []tsmap.Row
	for _, r := range rows {
		if r.Status == tsmap.StatusMissing {
			missing = append(missing, r)
		}
	}
	sort.SliceStable(missing, func(i, j int) bool {
		if missing[i].Path != missing[j].Path {
			return missing[i].Path < missing[j].Path
		}
		return missing[i].Key < missing[j].Key
	})
	if err := tsmap.WriteAllow(filepath.Join(dir, tsmap.AllowFile), missing); err != nil {
		return err
	}
	return tsmap.WriteCeilings(filepath.Join(dir, "ceilings.go"), missing)
}

// evalSample measures the committed map against a hand-read verdict file.
func evalSample(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	rows, err := tsmap.LoadMapDir(dir)
	if err != nil {
		return err
	}
	fmt.Print(tsmap.Eval(rows, tsmap.ParseSample(b)))
	return nil
}
