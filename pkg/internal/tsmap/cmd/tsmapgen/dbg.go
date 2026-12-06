package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsmap"
)

// show prints the extractor's cases of one TS test file at the pinned commit.
func show(p string) error {
	g, err := source()
	if err != nil {
		return err
	}
	s, err := g.Read(p)
	if err != nil {
		return err
	}
	for _, c := range tsmap.ExtractFile(p, s) {
		fmt.Println(c.Line, c.Flags, c.Each, c.ChainTitle())
	}
	return nil
}

// oldstats reports how many rows of the old coverage report find a snapshot
// row (by path and normalised title), to show where reuse is lost.
func oldstats(oldPath string) error {
	b, err := os.ReadFile(oldPath)
	if err != nil {
		return err
	}
	old := tsmap.ReadOldMap(b)
	sb, err := os.ReadFile(filepath.Join(dir, tsmap.SnapshotFile))
	if err != nil {
		return err
	}
	snap, err := tsmap.DecodeSnapshot(sb)
	if err != nil {
		return err
	}
	paths := map[string]bool{}
	titles := map[string]int{}
	for _, r := range snap.Rows {
		paths[r.Path] = true
		titles[r.Path+"\x00"+tsmap.Norm(tsmap.StripOcc(r.ChainTitle))]++
	}
	var total, noPath, noTitle, found int
	var samples []string
	for _, o := range old {
		if !strings.HasPrefix(strings.ToLower(o.Status), "ported") {
			continue
		}
		total++
		switch {
		case !paths[o.Path]:
			noPath++
			if len(samples) < 5 {
				samples = append(samples, "nopath "+o.Path)
			}
		case !hasTitle(snap.Rows, o):
			noTitle++
			if len(samples) < 12 {
				samples = append(samples, "notitle "+o.Path+" :: "+o.Title)
			}
		default:
			found++
		}
	}
	fmt.Println("ported rows", total, "path-not-found", noPath, "title-not-found", noTitle, "found", found)
	fmt.Println(strings.Join(samples, "\n"))
	return nil
}

func hasTitle(rows []tsmap.Row, o tsmap.OldRow) bool {
	n := tsmap.Norm(o.Title)
	for _, r := range rows {
		if r.Path != o.Path {
			continue
		}
		f := tsmap.Norm(tsmap.StripOcc(r.ChainTitle))
		if f == n || strings.HasSuffix(f, " "+n) {
			return true
		}
	}
	return false
}
