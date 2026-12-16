package tsfixture_test

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/gmicloud"
)

// A unit call keeps its arguments exactly as recorded (key order included)
// next to the decoded form, and the recorder's flags.
func TestFnCallKeepsTheRecordedArguments(t *testing.T) {
	var c tsfixture.FnCall
	in := `{"fn":"parse","file":"src/p.ts","args":[{"b":1,"a":{"z":true,"y":null}}],"result":"ok","error":null,"argsFlags":["function"],"resultFlags":["stream"]}`
	if err := json.Unmarshal([]byte(in), &c); err != nil {
		t.Fatal(err)
	}
	if got, want := string(c.ArgsRaw), `[{"b":1,"a":{"z":true,"y":null}}]`; got != want {
		t.Fatalf("ArgsRaw = %s, want %s", got, want)
	}
	args, ok := c.Args.([]interface{})
	if !ok || len(args) != 1 {
		t.Fatalf("Args = %#v, want one decoded argument", c.Args)
	}
	if m, _ := args[0].(map[string]interface{}); m["b"] != float64(1) {
		t.Fatalf("Args[0] = %#v", args[0])
	}
	if c.Fn != "parse" || c.File != "src/p.ts" || c.Result != "ok" || c.Error != nil {
		t.Fatalf("decoded %+v", c)
	}
	if len(c.ArgsFlags) != 1 || c.ArgsFlags[0] != "function" || len(c.ResultFlag) != 1 || c.ResultFlag[0] != "stream" {
		t.Fatalf("flags %v / %v", c.ArgsFlags, c.ResultFlag)
	}
	// The raw arguments are a copy, not a view of the input buffer.
	buf := []byte(in)
	var d tsfixture.FnCall
	if err := json.Unmarshal(buf, &d); err != nil {
		t.Fatal(err)
	}
	for i := range buf {
		buf[i] = ' '
	}
	if string(d.ArgsRaw) != `[{"b":1,"a":{"z":true,"y":null}}]` {
		t.Fatalf("ArgsRaw changed with the input buffer: %q", d.ArgsRaw)
	}
	if err := json.Unmarshal([]byte(`{"fn":1}`), &d); err == nil {
		t.Fatal("a malformed unit call decoded without an error")
	}
}

func writeRec(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "x.jsonl.gz")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := gzip.NewWriter(f)
	for _, l := range lines {
		if _, err := z.Write([]byte(l + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// ReadRec reads the header line and the assertion recorder's fields of each
// record.
func TestReadRecReadsTheHeaderAndTheAssertionFields(t *testing.T) {
	path := writeRec(t,
		`{"$header":{"format":2,"pin":"abc123","recorderSha256":"h","package":"ai","testFile":"src/x.test.ts","records":2}}`,
		`{"test":"a > one","calls":[],"http":[],"seq":1,"fncalls":[{"fn":"f","file":"src/x.ts","args":[{"k":2,"j":1}],"result":3,"error":null}],`+
			`"assertions":[{"i":0,"matcher":"toEqual","mods":["not"],"line":12,"lastCall":0,"received":3,"expected":[4],"failed":true,"failure":"boom"}],`+
			`"assertionCalls":1,"expectedAssertions":1,"vi":{"fn":2},"fileVi":["mock"],"key":"k1","status":"fail","complete":true,"partial":["module-mock"]}`,
		`{"test":"a > two","calls":[],"http":[]}`,
	)
	h, recs, err := tsfixture.ReadRec(path)
	if err != nil {
		t.Fatal(err)
	}
	if h.Format != 2 || h.Pin != "abc123" || h.RecorderSHA256 != "h" || h.Package != "ai" || h.TestFile != "src/x.test.ts" || h.Records != 2 {
		t.Fatalf("header %+v", h)
	}
	if len(recs) != 2 {
		t.Fatalf("%d records, want 2", len(recs))
	}
	w := recs[0]
	if w.Test != "a > one" || w.Seq != 1 || w.AssertionCalls != 1 || w.ExpectedAssertions == nil || *w.ExpectedAssertions != 1 {
		t.Fatalf("record %+v", w)
	}
	if w.Key != "k1" || w.Status != "fail" || !w.Complete || len(w.Partial) != 1 || w.Vi["fn"] != 2 || len(w.FileVi) != 1 {
		t.Fatalf("join fields %+v", w)
	}
	if len(w.FnCalls) != 1 || string(w.FnCalls[0].ArgsRaw) != `[{"k":2,"j":1}]` {
		t.Fatalf("fncalls %+v", w.FnCalls)
	}
	if len(w.Assertions) != 1 {
		t.Fatalf("assertions %+v", w.Assertions)
	}
	a := w.Assertions[0]
	if a.Matcher != "toEqual" || len(a.Mods) != 1 || a.Line != 12 || a.Received != float64(3) || len(a.Expected) != 1 || !a.Failed || a.Failure != "boom" {
		t.Fatalf("assertion %+v", a)
	}
	if recs[1].Test != "a > two" || recs[1].FnCalls != nil || recs[1].Assertions != nil {
		t.Fatalf("second record %+v", recs[1])
	}

	// Without a header line the first line is a record.
	h, recs, err = tsfixture.ReadRec(writeRec(t, `{"test":"only","calls":[],"http":[]}`))
	if err != nil || h != (tsfixture.RecHeader{}) || len(recs) != 1 || recs[0].Test != "only" {
		t.Fatalf("headerless: %+v %+v %v", h, recs, err)
	}
	// A malformed record is an error, not a skipped line.
	if _, _, err := tsfixture.ReadRec(writeRec(t, `{"$header":{"format":2}}`, `{"test":`)); err == nil {
		t.Fatal("a malformed record read without an error")
	}
}

// WireSuite.Observe sees, after a replay, the result of every recorded call
// and the wire differences.
func TestWireSuiteObserveSeesEveryCall(t *testing.T) {
	file := "../../providers/testdata/tswire/openai-compatible.jsonl.gz"
	const name = "doGenerate > should extract usage"
	var w tsfixture.WireTest
	found := false
	for _, x := range tsfixture.LoadWire(t, file) {
		if x.Test == name && len(x.Calls) == 1 && x.Calls[0].Model.Cls == "OpenAICompatibleChatLanguageModel" {
			w, found = x, true
			break
		}
	}
	if !found {
		t.Fatalf("no chat-model test %q in %s", name, file)
	}
	tsfixture.LearnWirePrefixesOf([]tsfixture.WireTest{w})
	tsfixture.GuardWire(t)
	var calls int
	var got []tsfixture.WireGot
	var diffs []string
	var server *tsfixture.WireServer
	s := tsfixture.WireSuite{
		Provider: func(base string, m tsfixture.WireModel) (provider.Provider, error) {
			return gmicloud.New(gmicloud.Config{APIKey: "test-api-key", BaseURL: base}), nil
		},
		Observe: func(_ tsfixture.WireTest, g []tsfixture.WireGot, srv *tsfixture.WireServer, d []string) {
			calls++
			got, server, diffs = g, srv, d
		},
	}
	t.Run("replay", func(t *testing.T) {
		tsfixture.ReplayWireTest(t, "openai-compatible", s, w)
	})
	if calls != 1 {
		t.Fatalf("Observe called %d times, want 1", calls)
	}
	if server == nil {
		t.Fatal("Observe got no server")
	}
	if len(got) != len(w.Calls) {
		t.Fatalf("Observe got %d results, want one per recorded call (%d)", len(got), len(w.Calls))
	}
	if got[0].Err != nil || got[0].Result == nil {
		t.Fatalf("call result %+v", got[0])
	}
	if _, ok := got[0].Result["usage"]; !ok {
		t.Fatalf("call result has no usage: %v", got[0].Result)
	}
	if len(diffs) != 0 {
		t.Fatalf("wire differences %v", diffs)
	}
}
