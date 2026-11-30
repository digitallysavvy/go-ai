package workflow

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// The matrix cannot run v0.5.2 in-process on a cyclic input or schema or an
// exponential schema DAG: v0.5.2 may overflow the stack (fatal, not a panic)
// or never return. testdata/v052_skipped_cells.tsv records, per cell, what
// v0.5.2 does there, established in a child process with a 3 s timeout and a
// 256 MB stack: overflow, hang, panic, or the class it returned. The matrix
// requires a row for every such cell. R110WFV_CONFIRM=1 re-runs every child
// and fails on any difference from the file (R110WFV_CONFIRM=write rewrites it).

const r110wfvCellEnv = "R110WFV_ORACLE_CELL"

// TestR110wfvOracleCell is the child: it runs one named cell through v0.5.2.
func TestR110wfvOracleCell(t *testing.T) {
	name := os.Getenv(r110wfvCellEnv)
	if name == "" {
		t.Skip("child process of TestR110wfvSkippedCellsConfirmed")
	}
	debug.SetMaxStack(256 << 20)
	for _, c := range r110wfvCases() {
		if c.kind.name+"\t"+c.shape.name == name {
			var res r110wfvResult
			func() {
				defer func() {
					if p := recover(); p != nil {
						res = r110wfvResult{class: "panic"}
					}
				}()
				res = r110wfvOracle(c.shape.schema(), c.shape.place(c.kind.build()))
			}()
			fmt.Printf("R110WFV_CELL_RESULT=%s\n", res.class)
			return
		}
	}
	t.Fatalf("no cell %q", name)
}

func r110wfvRunCell(name string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestR110wfvOracleCell$", "-test.count=1")
	cmd.Env = append(os.Environ(), r110wfvCellEnv+"="+name)
	cmd.Stdin = nil
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	_ = cmd.Run()
	s := out.String()
	switch {
	case ctx.Err() != nil:
		return "hang"
	case strings.Contains(s, "goroutine stack exceeds"):
		return "overflow"
	case strings.Contains(s, "R110WFV_CELL_RESULT="):
		v := s[strings.Index(s, "R110WFV_CELL_RESULT=")+len("R110WFV_CELL_RESULT="):]
		return strings.Fields(v)[0]
	case strings.Contains(s, "fatal error"):
		return "fatal"
	}
	return "unknown"
}

func TestR110wfvSkippedCellsConfirmed(t *testing.T) {
	mode := os.Getenv("R110WFV_CONFIRM")
	recorded := r110wfvLoadSkipped(t)
	var names []string
	for _, c := range r110wfvCases() {
		if c.kind.cyclic || c.shape.cyclic || c.shape.explosive {
			names = append(names, c.kind.name+"\t"+c.shape.name)
		}
	}
	for _, n := range names {
		if _, ok := recorded[n]; !ok {
			t.Errorf("cell %q has no row in v052_skipped_cells.tsv", n)
		}
	}
	if len(recorded) != len(names) {
		t.Errorf("v052_skipped_cells.tsv has %d rows for %d cells", len(recorded), len(names))
	}
	if mode == "" {
		t.Skip("R110WFV_CONFIRM=1 re-runs v0.5.2 on every cell in a child process")
	}
	got := make([]string, len(names))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for i, n := range names {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, n string) {
			defer wg.Done()
			defer func() { <-sem }()
			got[i] = r110wfvRunCell(n)
		}(i, n)
	}
	wg.Wait()
	lines := []string{"# kind\tshape\tv0.5.2 outcome in a child process (3 s timeout, 256 MB stack): overflow, hang, panic, fatal or the class returned. Regenerate: R110WFV_CONFIRM=write go test -run TestR110wfvSkippedCellsConfirmed ./pkg/workflow"}
	tally := map[string]int{}
	for i, n := range names {
		tally[got[i]]++
		lines = append(lines, n+"\t"+got[i])
		if mode != "write" && recorded[n] != got[i] {
			t.Errorf("%s: recorded %q, child %q", n, recorded[n], got[i])
		}
	}
	sort.Strings(lines[1:])
	if mode == "write" {
		if err := os.WriteFile("testdata/v052_skipped_cells.tsv", []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("v0.5.2 on %d skipped cells: %v", len(names), tally)
}
