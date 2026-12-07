package tsmap

import (
	"reflect"
	"strings"
	"testing"
)

func titles(cs []Case) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.ChainTitle())
	}
	return out
}

func TestExtractNestedDescribes(t *testing.T) {
	src := `
import { describe, it, expect } from 'vitest';
describe('outer', () => {
  it('first', () => {});
  describe("inner", function () {
    it('second', async () => { expect(1).toBe(1); });
    describe(` + "`deep`" + `, () => {
      test('third', () => {});
    });
    it('after deep', () => {});
  });
  it('back in outer', () => {});
});
it('top level', () => {});
`
	got := titles(ExtractFile("a.test.ts", src))
	want := []string{
		"outer > first",
		"outer > inner > second",
		"outer > inner > deep > third",
		"outer > inner > after deep",
		"outer > back in outer",
		"top level",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestExtractIgnoresCommentsAndStrings(t *testing.T) {
	src := "describe('d', () => {\n" +
		"  // it('in a line comment', () => {});\n" +
		"  /* it('in a block comment', () => {});\n     test('also', () => {}); */\n" +
		"  const s = \"it('in a string', () => {})\";\n" +
		"  const u = 'test(\"in a single-quoted string\")';\n" +
		"  const t = `it('in a template ${ 'x' } literal', () => {})`;\n" +
		"  const r = /it\\('in a regex'/;\n" +
		"  /* collectUIMessages tests removed\n" +
		"    it('commented out like workflow-agent', async () => {});\n" +
		"  */\n" +
		"  it('real', () => {});\n" +
		"});\n"
	got := titles(ExtractFile("a.test.ts", src))
	if !reflect.DeepEqual(got, []string{"d > real"}) {
		t.Fatalf("got %q", got)
	}
}

func TestExtractRegexAndDivision(t *testing.T) {
	src := "describe('d', () => {\n" +
		"  const a = x / 2; const b = y / 3; // it('division is not a regex', () => {})\n" +
		"  const re = /[\"'`]/g; const q = /\\//.test(z);\n" +
		"  it('after regex with quotes', () => { expect('a').toMatch(/it\\(['\"]/); });\n" +
		"  it('and one more', () => {});\n" +
		"});\n"
	got := titles(ExtractFile("a.test.ts", src))
	want := []string{"d > after regex with quotes", "d > and one more"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestExtractTemplateTitles(t *testing.T) {
	src := "describe('d', () => {\n" +
		"  it(`plain template`, () => {});\n" +
		"  it(`with ${`nested ${'x'}`} substitution`, () => {});\n" +
		"  it(`multi\nline`, () => {});\n" +
		"  it('con' + 'cat' + `enated`, () => {});\n" +
		"  it(name, () => {});\n" +
		"  it(`${prefix} and more`, () => {});\n" +
		"});\n"
	cs := ExtractFile("a.test.ts", src)
	if len(cs) != 6 {
		t.Fatalf("got %d cases: %q", len(cs), titles(cs))
	}
	wantTitle := []string{"plain template", "with ${`nested ${'x'}`} substitution", "multi\nline", "concatenated", "name", "${prefix} and more"}
	wantDyn := []bool{false, true, false, false, true, true}
	for i, c := range cs {
		if c.Title != wantTitle[i] {
			t.Errorf("case %d title %q, want %q", i, c.Title, wantTitle[i])
		}
		if c.HasFlag("dynamic") != wantDyn[i] {
			t.Errorf("case %d (%q) dynamic=%v, want %v", i, c.Title, c.HasFlag("dynamic"), wantDyn[i])
		}
	}
}

func TestExtractEach(t *testing.T) {
	src := `
describe('d', () => {
  it.each([1, 2, 3])('literal %i', n => {});
  it.each([
    ['a', 1],
    ['b', 2],
  ])('trailing comma %s', (s, n) => {});
  it.each<'wait' | 'kill'>(['wait', 'kill'])('generic %s', m => {});
  it.each(table)('identifier table %s', x => {});
  it.each([...base, 'x'])('spread table %s', x => {});
  it.each(['a'].map(x => x))('mapped table %s', x => {});
  it.each` + "`" + `
    a    | b
    ${1} | ${2}
    ${3} | ${4}
  ` + "`" + `('tagged $a $b', ({ a, b }) => {});
  describe.each([['x'], ['y']])('suite %s', name => {
    it('inside each describe', () => {});
  });
  it.skip.each([1, 2])('skipped each %i', () => {});
  it.each(['required', { type: 'tool', toolName: 't' }] as const)('as const %j', () => {});
  it.each([])('empty %s', () => {});
});
`
	cs := ExtractFile("a.test.ts", src)
	type exp struct {
		title string
		each  int
		dyn   bool
		flags string
	}
	want := []exp{
		{"literal %i", 3, false, "each"},
		{"trailing comma %s", 2, false, "each"},
		{"generic %s", 2, false, "each"},
		{"identifier table %s", 0, true, "each,dynamic"},
		{"spread table %s", 0, true, "each,dynamic"},
		{"mapped table %s", 0, true, "each,dynamic"},
		{"tagged $a $b", 2, false, "each"},
		{"inside each describe", 0, false, ""},
		{"skipped each %i", 2, false, "skip,each"},
		{"as const %j", 2, false, "each"},
		{"empty %s", 0, true, "each,dynamic"},
	}
	if len(cs) != len(want) {
		t.Fatalf("got %d cases: %q", len(cs), titles(cs))
	}
	for i, w := range want {
		c := cs[i]
		if c.Title != w.title || c.Each != w.each || c.HasFlag("dynamic") != w.dyn || strings.Join(c.Flags, ",") != w.flags {
			t.Errorf("case %d: got title=%q each=%d flags=%v; want %+v", i, c.Title, c.Each, c.Flags, w)
		}
	}
	if got := strings.Join(cs[7].Chain, ">"); got != "d>suite %s" {
		t.Errorf("describe.each chain = %q", got)
	}
}

func TestExtractModifiers(t *testing.T) {
	src := `
describe.skip('skipped suite', () => {
  it('inside skipped suite', () => {});
});
describe('d', () => {
  it.skip('skipped', () => {});
  it.todo('todo');
  it.only('only', () => {});
  test.concurrent('concurrent', async () => {});
  it.skipIf(process.platform === 'win32')('skipIf', () => {});
  it.runIf(isNode(24, 15))('runIf', () => {});
  it.fails('fails', () => {});
  it('with options', { timeout: 1000 }, () => {});
  test.extend({ x: 1 });
  const it2 = it;
  someObject.it('member call is not a case', () => {});
});
`
	cs := ExtractFile("a.test.ts", src)
	var got []string
	for _, c := range cs {
		got = append(got, c.ChainTitle()+"|"+strings.Join(c.Flags, ","))
	}
	want := []string{
		"skipped suite > inside skipped suite|",
		"d > skipped|skip",
		"d > todo|todo",
		"d > only|only",
		"d > concurrent|concurrent",
		"d > skipIf|skipIf",
		"d > runIf|runIf",
		"d > fails|fails",
		"d > with options|",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got\n%q\nwant\n%q", got, want)
	}
}

func TestExtractLinesAndDuplicates(t *testing.T) {
	src := "describe('d', () => {\n  it('same', () => {});\n\n  it('same', () => {});\n  it('other', () => {});\n});\n"
	cs := ExtractFile("a.test.ts", src)
	if cs[0].Line != 2 || cs[1].Line != 4 || cs[2].Line != 5 {
		t.Fatalf("lines %d %d %d", cs[0].Line, cs[1].Line, cs[2].Line)
	}
	keys, cts := UniqueKeys(cs)
	if cts[0] != "d > same" || cts[1] != "d > same #2" || cts[2] != "d > other" {
		t.Fatalf("chain titles %q", cts)
	}
	if keys[0] == keys[1] || keys[0] == keys[2] {
		t.Fatalf("keys not unique: %v", keys)
	}
	if k := Key("a.test.ts", "d > same", 1); k != keys[0] {
		t.Fatalf("key is not a function of path, chain and occurrence")
	}
}

func TestExtractCallbackShapes(t *testing.T) {
	src := `
describe('arrow with params', ({ a }) => {
  it('one', () => {});
});
describe('function', function () {
  it('two', () => {});
});
describe('async', async () => {
  it('three', () => {});
});
describe('options first', () => {
  const o = { it: 1 };
  it('four', () => {});
});
describe('named callback', someCallback);
it('five', () => {});
`
	got := titles(ExtractFile("a.test.ts", src))
	want := []string{"arrow with params > one", "function > two", "async > three", "options first > four", "five"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestLexerEdgeCases(t *testing.T) {
	// regex after return / typeof, division after a closing paren, a '}'
	// followed by a regex literal, unterminated-looking slashes in strings
	src := "describe('d', () => {\n" +
		"  const f = () => { return /it\\('x'/.test(a); };\n" +
		"  const g = (a + b) / 2 / 3;\n" +
		"  const h = \"a // not a comment\"; const i = 'b /* not a comment */';\n" +
		"  it('survives', () => {});\n" +
		"});\n"
	got := titles(ExtractFile("a.test.ts", src))
	if !reflect.DeepEqual(got, []string{"d > survives"}) {
		t.Fatalf("got %q", got)
	}
}

func TestGrepCount(t *testing.T) {
	src := "  it('a', () => {});\n    test.each([1])('b', () => {});\n// it('c')\n  it.skip('d', () => {});\nconst x = 1; it('e', f);\n"
	if n := GrepCount(src); n != 2 {
		t.Fatalf("GrepCount = %d, want 2 (it and test.each; not a comment, not .skip, not mid-line)", n)
	}
}

func TestExplainDiff(t *testing.T) {
	src := "  it.skipIf(x)('a', () => {});\n  /*\n  it('b', () => {});\n  */\n  it('c', () => {});\n"
	cs := ExtractFile("a.test.ts", src)
	d := ExplainDiff(src, cs)
	if !strings.Contains(d, "extractor-only L1") || !strings.Contains(d, "grep-only L3") {
		t.Fatalf("ExplainDiff = %q", d)
	}
}

func TestSnapshotRoundTrip(t *testing.T) {
	cs := ExtractFile("packages/x/src/a.test.ts", "describe('d\\tx', () => {\n it('a\\nb', () => {});\n it.each([1,2])('c %i', () => {});\n});\n")
	rows := RowsFromCases(cs)
	enc := EncodeSnapshot("deadbeef", rows)
	snap, err := DecodeSnapshot(enc)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Commit != "deadbeef" || !reflect.DeepEqual(snap.Rows, rows) {
		t.Fatalf("round trip differs:\n%+v\n%+v", snap.Rows, rows)
	}
	if snap.Rows[0].ChainTitle != "d\tx > a\nb" || snap.Rows[1].Each != 2 {
		t.Fatalf("unexpected rows %+v", snap.Rows)
	}
}

func TestSnapshotDetectsEdits(t *testing.T) {
	rows := RowsFromCases(ExtractFile("packages/x/src/a.test.ts", "it('a', () => {});\n"))
	enc := EncodeSnapshot("deadbeef", rows)
	zr := decompress(t, enc)
	zr = []byte(strings.Replace(string(zr), "\ta\t", "\tb\t", 1))
	if _, err := DecodeSnapshot(compress(t, zr)); err == nil {
		t.Fatal("an edited snapshot body was accepted")
	}
}

func TestTitleMatcher(t *testing.T) {
	cases := []struct {
		chainTitle, rec string
		want            bool
	}{
		{"A > b c", "A > b c", true},
		{"A > b c", "A > b  c.", true},
		{"A > b c", "A > b d", false},
		{"A > runs with %s", "A > runs with gpt-5", true},
		{"A > runs with %s", "A > runs without", false},
		{"A > row $name works", "A > row foo works", true},
		{"A > ${x} and more", "A > thing and more", true},
		{"A > b #2", "A > b", true},
	}
	for _, c := range cases {
		if got := titleMatcher(c.chainTitle)(c.rec); got != c.want {
			t.Errorf("titleMatcher(%q)(%q) = %v, want %v", c.chainTitle, c.rec, got, c.want)
		}
	}
}

func TestNormAndCamel(t *testing.T) {
	if got := Norm("  Should: handle `X`, y-z!  "); got != "should handle x y z" {
		t.Errorf("Norm = %q", got)
	}
	if got := Norm(splitCamel("TestStreamText_OnChunkOrder")); got != "stream text on chunk order" {
		t.Errorf("splitCamel = %q", got)
	}
}

func TestScope(t *testing.T) {
	if InScope("react") || !InScope("openai") {
		t.Fatal("scope table wrong")
	}
	if got := NoCounterpart([]string{"vue", "ai", "angular"}); !reflect.DeepEqual(got, []string{"angular", "vue"}) {
		t.Fatalf("NoCounterpart = %q", got)
	}
	if TSPackage("packages/provider-utils/src/x.test.ts") != "provider-utils" {
		t.Fatal("TSPackage")
	}
	if !IsTestFile("packages/ai/src/a.test.ts") || IsTestFile("packages/ai/src/a.ts") || IsTestFile("examples/x/a.test.ts") || IsTestFile("packages/ai/src/a.test-d.ts") {
		t.Fatal("IsTestFile")
	}
}
