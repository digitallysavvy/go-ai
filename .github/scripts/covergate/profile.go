package main

import (
	"bufio"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// Block is one block of a Go coverage profile.
type Block struct {
	File           string // import path of the file, as in the profile
	SL, SC, EL, EC int
	NumStmt        int
	Count          int64
}

// Profile is a parsed coverage profile.
type Profile struct {
	Mode   string
	Blocks []Block
}

// ParseProfile reads a profile in the format of go test -coverprofile.
func ParseProfile(r io.Reader) (*Profile, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	p := &Profile{}
	n := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		n++
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "mode:") {
			p.Mode = strings.TrimSpace(strings.TrimPrefix(line, "mode:"))
			continue
		}
		b, err := parseBlock(line)
		if err != nil {
			return nil, fmt.Errorf("line %d: %v", n, err)
		}
		p.Blocks = append(p.Blocks, b)
	}
	return p, sc.Err()
}

func parseBlock(line string) (Block, error) {
	var b Block
	colon := strings.LastIndex(line, ":")
	if colon < 0 {
		return b, fmt.Errorf("no colon in %q", line)
	}
	b.File = line[:colon]
	var rest string
	f := strings.Fields(line[colon+1:])
	if len(f) != 3 {
		return b, fmt.Errorf("want 3 fields after the file in %q", line)
	}
	rest = f[0]
	var err error
	if b.NumStmt, err = strconv.Atoi(f[1]); err != nil {
		return b, err
	}
	if b.Count, err = strconv.ParseInt(f[2], 10, 64); err != nil {
		return b, err
	}
	rng := strings.SplitN(rest, ",", 2)
	if len(rng) != 2 {
		return b, fmt.Errorf("bad range %q", rest)
	}
	if b.SL, b.SC, err = parsePos(rng[0]); err != nil {
		return b, err
	}
	if b.EL, b.EC, err = parsePos(rng[1]); err != nil {
		return b, err
	}
	return b, nil
}

func parsePos(s string) (int, int, error) {
	a, b, ok := strings.Cut(s, ".")
	if !ok {
		return 0, 0, fmt.Errorf("bad position %q", s)
	}
	l, err := strconv.Atoi(a)
	if err != nil {
		return 0, 0, err
	}
	c, err := strconv.Atoi(b)
	return l, c, err
}

type blockKey struct {
	File           string
	SL, SC, EL, EC int
	NumStmt        int
}

// Merge adds the counts of equal blocks (same file, range and statement
// count) of all profiles. The output is sorted, so it is deterministic. A
// block of the same range with a different statement count is a profile of
// another source version and is an error.
func Merge(ps []*Profile) (*Profile, error) {
	counts := map[blockKey]int64{}
	type pos struct {
		File           string
		SL, SC, EL, EC int
	}
	stm := map[pos]int{}
	for _, p := range ps {
		for _, b := range p.Blocks {
			k := blockKey{b.File, b.SL, b.SC, b.EL, b.EC, b.NumStmt}
			ps := pos{b.File, b.SL, b.SC, b.EL, b.EC}
			if old, ok := stm[ps]; ok && old != b.NumStmt {
				return nil, fmt.Errorf("block %s:%d.%d,%d.%d has %d and %d statements: profiles of different sources", b.File, b.SL, b.SC, b.EL, b.EC, old, b.NumStmt)
			}
			stm[ps] = b.NumStmt
			counts[k] += b.Count
		}
	}
	out := &Profile{Mode: "atomic"}
	for k, c := range counts {
		out.Blocks = append(out.Blocks, Block{k.File, k.SL, k.SC, k.EL, k.EC, k.NumStmt, c})
	}
	sort.Slice(out.Blocks, func(i, j int) bool {
		a, b := out.Blocks[i], out.Blocks[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.SL != b.SL {
			return a.SL < b.SL
		}
		if a.SC != b.SC {
			return a.SC < b.SC
		}
		if a.EL != b.EL {
			return a.EL < b.EL
		}
		return a.EC < b.EC
	})
	return out, nil
}

// Write writes the profile in go tool cover's format.
func (p *Profile) Write(w io.Writer) error {
	bw := bufio.NewWriter(w)
	mode := p.Mode
	if mode == "" {
		mode = "atomic"
	}
	_, _ = fmt.Fprintf(bw, "mode: %s\n", mode)
	for _, b := range p.Blocks {
		_, _ = fmt.Fprintf(bw, "%s:%d.%d,%d.%d %d %d\n", b.File, b.SL, b.SC, b.EL, b.EC, b.NumStmt, b.Count)
	}
	return bw.Flush()
}
