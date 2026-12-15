package tsmap

import (
	"strings"
	"testing"
)

// wireTree writes a fake module root with recordings (empty files, only the
// names matter) and one wire test file.
func wireTree(t *testing.T, recordings []string, relTest, src string) string {
	t.Helper()
	root := t.TempDir()
	for _, r := range recordings {
		writeFile(t, root, "pkg/providers/testdata/tswire/"+r, "")
	}
	writeFile(t, root, relTest, src)
	return root
}

func replayEntry(test string, calls ...WireCall) WireEntry {
	return WireEntry{Test: test, Replayable: true, Calls: calls}
}

var embedCall = WireCall{"doEmbed", "X", "p", "m"}

// A suite kept in a variable and replayed over a glob of recordings (the old
// openai shape) is read: each recording of the glob gets the suite, and the
// suite's Skip list, SkipLanguage and unsupported calls still decide credit.
func TestWireSuitesVariableAndGlobLoop(t *testing.T) {
	root := wireTree(t, []string{"openai__a.jsonl.gz", "openai__b.jsonl.gz", "other__c.jsonl.gz"}, "pkg/providers/openai/ts_wire_test.go", `package openai_test

func TestTSWire(t *testing.T) {
	suite := tsfixture.WireSuite{
		SkipLanguage: true,
		Skip:         map[string]string{"A > skipped": "why", "~substr": "why"},
	}
	files, _ := filepath.Glob("../testdata/tswire/openai__*.jsonl.gz")
	for _, f := range files {
		f := f
		t.Run(f, func(t *testing.T) { tsfixture.RunWire(t, f, suite) })
	}
}
`)
	w, unresolved, err := WireSuitesChecked(root)
	if err != nil || len(unresolved) != 0 {
		t.Fatalf("err=%v unresolved=%v", err, unresolved)
	}
	o, ok := w["openai"]
	if !ok {
		t.Fatalf("openai suite not read: %v", w)
	}
	if len(o.Drivers) != 2 || o.Drivers["openai__a.jsonl.gz"] == "" || o.Drivers["openai__b.jsonl.gz"] == "" {
		t.Errorf("drivers = %v, want the two openai recordings", o.Drivers)
	}
	if _, ok := w["other"]; ok {
		t.Error("a recording outside the glob must not get a suite")
	}
	if !o.Replays(replayEntry("A > ok", embedCall)) {
		t.Error("an ordinary test of a globbed recording must count as replayed")
	}
	for _, c := range []struct {
		name string
		e    WireEntry
	}{
		{"Skip key", replayEntry("A > skipped", embedCall)},
		{"Skip substring", replayEntry("A > has substr in it", embedCall)},
		{"unsupported call kind", replayEntry("A > ok", WireCall{"doUnknown", "X", "p", "m"})},
		{"SkipLanguage", replayEntry("A > ok", WireCall{"doGenerate", "XLanguageModel", "p", "m"})},
		{"no HTTP exchange", WireEntry{Test: "A > ok", Calls: []WireCall{embedCall}}},
		{"controlled stream", WireEntry{Test: "A > ok", Replayable: true, Controlled: true, Calls: []WireCall{embedCall}}},
	} {
		if o.Replays(c.e) {
			t.Errorf("%s: must not be credited", c.name)
		}
	}
}

// A table of recordings and suites ranged over inline (keyed and positional
// literals, a suite per row) gives each recording its own suite.
func TestWireSuitesTable(t *testing.T) {
	root := wireTree(t, nil, "pkg/providers/ts_wire_table_test.go", `package providers_test

type row struct {
	file  string
	suite tsfixture.WireSuite
}

func TestTable(t *testing.T) {
	for _, r := range []row{
		{file: "testdata/tswire/alpha.jsonl.gz", suite: tsfixture.WireSuite{LanguageResults: true}},
		{"testdata/tswire/beta__x.jsonl.gz", tsfixture.WireSuite{Skip: map[string]string{"B > no": "why"}}},
	} {
		tsfixture.RunWire(t, r.file, r.suite)
	}
}
`)
	w, unresolved, err := WireSuitesChecked(root)
	if err != nil || len(unresolved) != 0 {
		t.Fatalf("err=%v unresolved=%v", err, unresolved)
	}
	lang := replayEntry("A > t", WireCall{"doGenerate", "XLanguageModel", "p", "m"})
	if !w["alpha"].Replays(lang) {
		t.Error("alpha has LanguageResults: its language test is replayed")
	}
	if w["beta"].Replays(lang) {
		t.Error("beta has no LanguageResults: a language test is request only, and the alpha suite must not leak into it")
	}
	if w["beta"].Replays(replayEntry("B > no", embedCall)) || !w["beta"].Replays(replayEntry("B > yes", embedCall)) {
		t.Error("beta's Skip list is not applied")
	}
	if w["alpha"].Skip["B > no"] {
		t.Error("the beta Skip list leaked into alpha")
	}
}

// The registry loop (suite looked up in the wireSuites map) is a resolved
// call site, credited through the map.
func TestWireSuitesRegistryLoopResolves(t *testing.T) {
	root := wireTree(t, []string{"cohere.jsonl.gz"}, "pkg/providers/ts_wire_test.go", `package providers_test

var wireSuites = map[string]tsfixture.WireSuite{
	"cohere": {LanguageResults: true},
}

func TestTSWire(t *testing.T) {
	files, _ := filepath.Glob("testdata/tswire/*.jsonl.gz")
	for _, f := range files {
		pkg := "cohere"
		suite, ok := wireSuites[pkg]
		if !ok {
			continue
		}
		t.Run(pkg, func(t *testing.T) { tsfixture.RunWire(t, f, suite) })
	}
}
`)
	w, unresolved, err := WireSuitesChecked(root)
	if err != nil || len(unresolved) != 0 {
		t.Fatalf("err=%v unresolved=%v", err, unresolved)
	}
	if !w["cohere"].LanguageResults {
		t.Error("the registry entry is not read")
	}
}

// A RunWire call the reader cannot follow is reported, never silently
// ignored, and it credits nothing.
func TestWireSuitesUnresolvedCallSites(t *testing.T) {
	for name, body := range map[string]string{
		"path from the environment": `tsfixture.RunWire(t, os.Getenv("F"), tsfixture.WireSuite{LanguageResults: true})`,
		"suite from a helper":       `tsfixture.RunWire(t, "testdata/tswire/zz.jsonl.gz", buildSuite())`,
		"suite changed after":       "s := tsfixture.WireSuite{}\n\ts.Skip = nil\n\ttsfixture.RunWire(t, \"testdata/tswire/zz.jsonl.gz\", s)",
		"suite address taken":       "s := tsfixture.WireSuite{}\n\ttweak(&s)\n\ttsfixture.RunWire(t, \"testdata/tswire/zz.jsonl.gz\", s)",
		"glob from a variable":      "g := os.Getenv(\"G\")\n\tfs, _ := filepath.Glob(g)\n\tfor _, f := range fs {\n\t\ttsfixture.RunWire(t, f, tsfixture.WireSuite{})\n\t}",
	} {
		root := wireTree(t, []string{"zz.jsonl.gz"}, "pkg/providers/ts_wire_x_test.go", "package providers_test\n\nfunc TestX(t *testing.T) {\n\t"+body+"\n}\n")
		w, unresolved, err := WireSuitesChecked(root)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(unresolved) != 1 || !strings.Contains(unresolved[0], "ts_wire_x_test.go:") {
			t.Errorf("%s: unresolved = %v, want one entry naming the call site", name, unresolved)
		}
		if _, ok := w["zz"]; ok {
			t.Errorf("%s: an unresolved call site must credit nothing", name)
		}
		if _, err := WireSuites(root); err == nil || !strings.Contains(err.Error(), "ts_wire_x_test.go:") {
			t.Errorf("%s: WireSuites must fail on an unresolved call site, got %v", name, err)
		}
	}
}

// The literal call keeps working, and a non-wire RunWire (no recording path)
// is not a call site.
func TestWireSuitesLiteralCall(t *testing.T) {
	root := wireTree(t, []string{"fal.jsonl.gz"}, "pkg/providers/fal/ts_wire_test.go", `package fal_test

func TestTSWire(t *testing.T) {
	tsfixture.RunWire(t, "../testdata/tswire/fal.jsonl.gz", tsfixture.WireSuite{Skip: map[string]string{"A > x": "why"}})
}
`)
	w, unresolved, err := WireSuitesChecked(root)
	if err != nil || len(unresolved) != 0 {
		t.Fatalf("err=%v unresolved=%v", err, unresolved)
	}
	if w["fal"].Replays(replayEntry("A > x", embedCall)) || !w["fal"].Replays(replayEntry("A > y", embedCall)) {
		t.Error("literal call suite not applied")
	}
	if got := w["fal"].Drivers["fal.jsonl.gz"]; got != "pkg/providers/fal/ts_wire_test.go:TestTSWire" {
		t.Errorf("driver = %q", got)
	}
}

// Every RunWire call site of the real tree is resolved.
func TestWireSuitesRealTreeResolves(t *testing.T) {
	w, unresolved, err := WireSuitesChecked("../../..")
	if err != nil {
		t.Fatal(err)
	}
	if len(unresolved) != 0 {
		t.Errorf("unresolved RunWire call sites:\n%s", strings.Join(unresolved, "\n"))
	}
	if len(w) < 40 {
		t.Errorf("only %d replay suites read", len(w))
	}
}
