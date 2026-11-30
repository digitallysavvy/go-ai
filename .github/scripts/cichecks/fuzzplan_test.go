package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
)

func TestParseFuzzList(t *testing.T) {
	out := "FuzzB\nFuzzA\nok  \tgithub.com/x/go-ai/pkg/b\t0.010s\n" +
		"ok  \tgithub.com/x/go-ai/pkg/c\t0.011s\n" +
		"FuzzZ\nok  \tgithub.com/x/go-ai/pkg/a\t0.012s\n" +
		"?   \tgithub.com/x/go-ai/pkg/d\t[no test files]\n"
	got, err := ParseFuzzList(out)
	if err != nil {
		t.Fatal(err)
	}
	want := []FuzzTarget{{"github.com/x/go-ai/pkg/a", "FuzzZ"}, {"github.com/x/go-ai/pkg/b", "FuzzA"}, {"github.com/x/go-ai/pkg/b", "FuzzB"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("targets = %v, want %v", got, want)
	}
	if got, err := ParseFuzzList("ok  \tgithub.com/x/p\t0.01s\n"); err != nil || len(got) != 0 {
		t.Errorf("no targets: %v %v", got, err)
	}
	if _, err := ParseFuzzList("# github.com/x/p\nbuild failed\n"); err == nil {
		t.Error("a build failure must be an error, not zero targets")
	}
}

func TestShardCount(t *testing.T) {
	for _, tc := range []struct{ targets, secs, over, budget, want int }{
		{0, 10, 20, 5, 0},   // nothing to run: no shard, the job is skipped
		{1, 10, 20, 5, 1},   // 10 targets of 30 s fit in 5 minutes
		{10, 10, 20, 5, 1},  //
		{11, 10, 20, 5, 2},  // one more than the budget: shard
		{30, 10, 20, 5, 3},  // the r109 plan: 3 shards of 5 min, not one of 10
		{31, 10, 20, 5, 4},  //
		{22, 60, 20, 30, 1}, // nightly: 22 targets of 80 s per 30 minutes
		{23, 60, 20, 30, 2},
		{5, 600, 20, 6, 5}, // a target longer than the budget gets its own shard
		{3, 10, 0, 6, 1},   // no overhead: the old plan
	} {
		if got := ShardCount(tc.targets, tc.secs, tc.over, tc.budget); got != tc.want {
			t.Errorf("ShardCount(%d, %d, %d, %d) = %d, want %d", tc.targets, tc.secs, tc.over, tc.budget, got, tc.want)
		}
	}
}

// TestPlanPartitionsAndStaysInBudget is the proof for any number of targets:
// the shards of ShardCount hold every target exactly once and no shard's
// planned time (seconds + overhead per target) exceeds the budget. The
// overhead makes the plan scale with discovery, not with a list.
func TestPlanPartitionsAndStaysInBudget(t *testing.T) {
	for _, cfg := range []struct{ secs, budget int }{{10, 5}, {10, 6}, {60, 30}} {
		for n := 0; n <= 200; n++ {
			var targets []FuzzTarget
			for i := 0; i < n; i++ {
				targets = append(targets, FuzzTarget{Pkg: "p" + strconv.Itoa(i%7), Name: "Fuzz" + strconv.Itoa(i)})
			}
			shards := ShardCount(n, cfg.secs, FuzzOverheadSeconds, cfg.budget)
			if (n == 0) != (shards == 0) {
				t.Fatalf("%d targets, %d shards", n, shards)
			}
			seen := map[FuzzTarget]int{}
			for i := 0; i < shards; i++ {
				mine := ShardOf(targets, i, shards)
				if got := len(mine) * (cfg.secs + FuzzOverheadSeconds); got > cfg.budget*60 {
					t.Fatalf("%d targets at %ds: shard %d of %d plans %d s, budget %d s", n, cfg.secs, i, shards, got, cfg.budget*60)
				}
				for _, tg := range mine {
					seen[tg]++
				}
			}
			if len(seen) != n {
				t.Fatalf("%d targets: shards cover %d", n, len(seen))
			}
			for tg, c := range seen {
				if c != 1 {
					t.Fatalf("%v is in %d shards", tg, c)
				}
			}
			if ShardSeconds(n, shards, cfg.secs, FuzzOverheadSeconds) > cfg.budget*60 {
				t.Fatalf("ShardSeconds over budget for %d targets", n)
			}
		}
	}
}

func TestShardOfPartitions(t *testing.T) {
	var targets []FuzzTarget
	for _, n := range []string{"FuzzA", "FuzzB", "FuzzC", "FuzzD", "FuzzE", "FuzzF", "FuzzG"} {
		targets = append(targets, FuzzTarget{"p", n})
	}
	for n := 1; n <= 4; n++ {
		seen := map[FuzzTarget]int{}
		for i := 0; i < n; i++ {
			for _, t := range ShardOf(targets, i, n) {
				seen[t]++
			}
		}
		if len(seen) != len(targets) {
			t.Errorf("%d shards cover %d of %d targets", n, len(seen), len(targets))
		}
		for tg, c := range seen {
			if c != 1 {
				t.Errorf("%d shards: %v in %d shards", n, tg, c)
			}
		}
	}
}

func TestFuzzArgs(t *testing.T) {
	got := fuzzArgs(FuzzTarget{"github.com/x/p", "FuzzParse"}, 10)
	want := []string{"test", "-run", "^$", "-fuzz", "^FuzzParse$", "-fuzztime", "10s", "github.com/x/p"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("args = %v, want %v", got, want)
	}
}

func TestFuzzDirs(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("pkg/a/a_test.go", "package a\n\nfunc FuzzA(f *testing.F) {}\n")
	write("pkg/b/b_test.go", "package b\n\nfunc TestB(t *testing.T) {}\n// func FuzzCommented(f *testing.F) {}\n")
	write("pkg/c/fuzz_test.go", "package c\n\nfunc Fuzz_Under(f *testing.F) {}\n")
	write("pkg/c/notatest.go", "package c\n\nfunc FuzzNot(f *testing.F) {}\n")
	write("examples/x/go.mod", "module x\n")
	write("examples/x/x_test.go", "package x\n\nfunc FuzzX(f *testing.F) {}\n")
	write("pkg/a/testdata/fuzz/FuzzA/seed", "go test fuzz v1\n")
	got, err := fuzzDirs(root)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"./pkg/a", "./pkg/c"}; !reflect.DeepEqual(got, want) {
		t.Errorf("dirs = %v, want %v", got, want)
	}
}

func TestNoFuzzTargetsToday(t *testing.T) {
	// The module this check lives in has no Fuzz function yet (they land with
	// the fuzz slice); the plan must then be empty and not an error. Once a
	// target exists this test still holds: it only checks the plan is
	// consistent.
	targets, err := findFuzzTargets(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	n := ShardCount(len(targets), 10, FuzzOverheadSeconds, 5)
	if (len(targets) == 0) != (n == 0) {
		t.Errorf("%d targets, %d shards", len(targets), n)
	}
}
