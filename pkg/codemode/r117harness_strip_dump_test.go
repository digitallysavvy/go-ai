package codemode

import (
	"fmt"
	"hash/fnv"
	"math/rand"
	"os"
	"strings"
	"testing"
)

// r117hSoup builds the differential corpus: seeded token soup over an
// alphabet that covers the stripper's syntax (types, generics, brackets,
// templates, regexes, comments, classes, non-ASCII, invalid UTF-8), plus the
// large repeated units.
func r117hSoup(n int) []string {
	atoms := []string{
		"const ", "let ", "var ", "function ", "class ", "interface ", "type ", "enum ", "declare ", "abstract ", "public ", "private ", "readonly ", "static ",
		"x", "y", "T", "Foo", "a", "b", "_", "$z", "é", "日本", "😀", "1", "0x1f", "1.5e3", "10n",
		": ", "?: ", "!", "!.", " as ", " satisfies ", " extends ", " implements ", "<", ">", "<T>", "<T, U>", "=>", "=", "==", "===", ".", "?.", "??", ",", ";", ":",
		"(", ")", "{", "}", "[", "]", " ", "  ", "\n", "\t", "\r\n", " ",
		"\"s\"", "'t'", "`u`", "`v ${x}`", "`w ${a as T} ${`n ${b}`}`", "/re/g", "/[/]/", "// c\n", "/* c */", "/*", "'", "\"", "`", "${", "/",
		"number", "string", "void", "unknown", "Array<number>", "Record<string, T>", "number[]", "| null", "& X", "keyof T", "typeof x",
		"return ", "if ", "else ", "new ", "this", "this: Window, ", "override ", "get ", "set ", "async ", "await ", "yield ", "of ", "in ",
		"++", "--", "+", "-", "*", "%", "&&", "||", "@dec ", "#priv",
	}
	rng := rand.New(rand.NewSource(117))
	var out []string
	for i := 0; i < n; i++ {
		k := 1 + rng.Intn(30)
		var b strings.Builder
		for j := 0; j < k; j++ {
			b.WriteString(atoms[rng.Intn(len(atoms))])
		}
		s := b.String()
		switch rng.Intn(12) {
		case 0:
			s += "\xff\xfe" // invalid UTF-8 tail
		case 1:
			s = "\xc3" + s // invalid lead
		case 2:
			if len(s) > 3 {
				s = s[:len(s)-1] // may cut a multi-byte rune
			}
		}
		out = append(out, s)
	}
	return out
}

func TestR117harnessStripDump(t *testing.T) {
	path := os.Getenv("R117_STRIP_DUMP")
	if path == "" {
		t.Skip("R117_STRIP_DUMP names the output file")
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	corpus := r117hSoup(60000)
	for _, n := range []int{1 << 12, 1 << 16, 1 << 20} {
		corpus = append(corpus, r117hStripCorpus(n))
	}
	// TSX-like and very long single-token inputs
	jsx := "const el = <div className=\"x\" onClick={() => go<T>(1)}>{a as string}<Foo<T> prop={x!} /></div>;\n"
	long := 1 << 20
	corpus = append(corpus,
		strings.Repeat(jsx, 2000),
		"const s = '"+strings.Repeat("a", long)+"';",
		"const s = \""+strings.Repeat("é", long/2)+"\";",
		"let "+strings.Repeat("x", long)+" = 1;",
		"// "+strings.Repeat("c", long)+"\nlet a: number = 1;",
		"/* "+strings.Repeat("😀", long/4)+" */ let a: number = 1;",
		"const re = /"+strings.Repeat("a", long)+"/g; let b: string = 'x';",
		"let n = "+strings.Repeat("1", long)+"; let c: number = n;",
		"const t = `"+strings.Repeat("t", long)+"${a as T}`;",
		"const t = `"+strings.Repeat("${", 200)+"x"+strings.Repeat("}", 200)+"`;",
		strings.Repeat("\xff", 100000),
		strings.Repeat("(", 255)+strings.Repeat(")", 255),
	)
	for i, src := range corpus {
		out, err := stripTypeScriptAnnotations(src)
		h := fnv.New64a()
		h.Write([]byte(out))
		e := ""
		if err != nil {
			e = err.Error()
		}
		if len(src) < 400 {
			_, _ = fmt.Fprintf(f, "%d\t%q\t%q\t%q\n", i, src, out, e)
		} else {
			_, _ = fmt.Fprintf(f, "%d\t%d\t%x\t%d\t%q\n", i, len(src), h.Sum64(), len(out), e)
		}
	}
}
