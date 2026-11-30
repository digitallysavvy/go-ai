package textdecode

import (
	"bytes"
	"testing"
	"unicode/utf8"
)

// Expected values follow the WHATWG Encoding Standard "UTF-8 decoder"
// (https://encoding.spec.whatwg.org/#utf-8-decoder), which TS TextDecoder
// (non-fatal) implements; TS callers: packages/provider-utils/src/response-handler.ts:30
// (`const textDecoder = new TextDecoder()`). Values are derived from the spec
// (a maximal invalid subpart is replaced by one U+FFFD), not from this
// package's output.
const fffd = "�"

// bomRune is U+FEFF, built without a literal BOM in the source file.
var bomRune = string(rune(0xFEFF))

var decodeCases = []struct {
	name string
	in   []byte
	want string // replacement of in, BOM untouched
}{
	{"nil", nil, ""},
	{"empty", []byte{}, ""},
	{"ascii", []byte("hello"), "hello"},
	{"valid multibyte", []byte("héllo 世界 \U0001F600"), "héllo 世界 \U0001F600"},
	{"literal U+FFFD stays", []byte("a�b"), "a�b"},
	{"lone continuation", []byte{0x80}, fffd},
	{"two lone continuations", []byte{0x80, 0x80}, fffd + fffd},
	{"0xFF", []byte{0xFF}, fffd},
	{"0xC0 overlong lead", []byte{0xC0, 0x80}, fffd + fffd},
	{"0xC1 overlong lead", []byte{0xC1, 0xBF}, fffd + fffd},
	{"truncated 2-byte at end", []byte("a\xC3"), "a" + fffd},
	{"truncated 3-byte is one FFFD", []byte("a\xE2\x82"), "a" + fffd},
	{"truncated 3-byte then ascii", []byte("\xE2\x82A"), fffd + "A"},
	{"truncated 4-byte is one FFFD", []byte("\xF0\x9F\x98"), fffd},
	{"truncated 4-byte then ascii", []byte("\xF0\x9F\x98A"), fffd + "A"},
	{"E0 overlong 3-byte", []byte{0xE0, 0x80, 0x80}, fffd + fffd + fffd},
	{"E0 90 80 is overlong (lower bound A0)", []byte{0xE0, 0x90, 0x80}, fffd + fffd + fffd},
	{"E0 9F BF is overlong", []byte{0xE0, 0x9F, 0xBF}, fffd + fffd + fffd},
	{"E0 with valid lower bound", []byte{0xE0, 0xA0, 0x80}, "ࠀ"},
	{"surrogate ED A0 80", []byte{0xED, 0xA0, 0x80}, fffd + fffd + fffd},
	{"ED 9F BF is last pre-surrogate", []byte{0xED, 0x9F, 0xBF}, "퟿"},
	{"F0 overlong 4-byte", []byte{0xF0, 0x80, 0x80, 0x80}, fffd + fffd + fffd + fffd},
	{"F0 8F BF BF is overlong (lower bound 90)", []byte{0xF0, 0x8F, 0xBF, 0xBF}, fffd + fffd + fffd + fffd},
	{"F0 with valid lower bound", []byte{0xF0, 0x90, 0x80, 0x80}, "\U00010000"},
	{"F4 90 above max", []byte{0xF4, 0x90, 0x80, 0x80}, fffd + fffd + fffd + fffd},
	{"F4 8F BF BF is max", []byte{0xF4, 0x8F, 0xBF, 0xBF}, "\U0010FFFF"},
	{"F5 invalid lead", []byte{0xF5, 0x80, 0x80, 0x80}, fffd + fffd + fffd + fffd},
	{"invalid between valid", []byte("ab\xFFcd"), "ab" + fffd + "cd"},
	{"two truncated seqs", []byte("\xE2\x82\xE2\x82"), fffd + fffd},
	{"lead followed by non-continuation lead", []byte("\xC3\xC3\xA9"), fffd + "é"},
	{"BOM bytes mid-stream stay", []byte("a\xEF\xBB\xBFb"), "a" + bomRune + "b"},
}

func TestReplaceInvalid(t *testing.T) {
	for _, tt := range decodeCases {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(ReplaceInvalid(tt.in)); got != tt.want {
				t.Errorf("ReplaceInvalid(% x) = %q, want %q", tt.in, got, tt.want)
			}
			if got := ReplaceInvalidString(string(tt.in)); got != tt.want {
				t.Errorf("ReplaceInvalidString(% x) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestReplaceInvalidValidInputReturnedAsIs(t *testing.T) {
	in := []byte("valid é")
	got := ReplaceInvalid(in)
	if &got[0] != &in[0] {
		t.Fatal("valid input should be returned without a copy")
	}
}

func TestReplaceInvalidOutputIsAlwaysValid(t *testing.T) {
	// Every single byte and every byte pair must decode to valid UTF-8.
	for a := 0; a < 256; a++ {
		for _, b := range []int{0x00, 0x41, 0x80, 0x8F, 0x90, 0x9F, 0xA0, 0xBF, 0xC0, 0xE0, 0xF0, 0xF4, 0xFF} {
			in := []byte{byte(a), byte(b)}
			out := ReplaceInvalidString(string(in))
			if !utf8.ValidString(out) || ReplaceInvalidString(out) != out {
				t.Fatalf("output for % x is not valid and stable: %q", in, out)
			}
		}
	}
}

func TestUTF8(t *testing.T) {
	bomSeq := []byte{0xEF, 0xBB, 0xBF}
	tests := []struct {
		name string
		in   []byte
		want string
	}{
		{"nil", nil, ""},
		{"only BOM", bomSeq, ""},
		{"BOM dropped", append(append([]byte{}, bomSeq...), "hi"...), "hi"},
		{"only one leading BOM dropped", append(append(append([]byte{}, bomSeq...), bomSeq...), "hi"...), bomRune + "hi"},
		{"BOM mid-text kept", append([]byte("a"), bomSeq...), "a" + bomRune},
		{"no BOM", []byte("hi"), "hi"},
		{"BOM then invalid", append(append([]byte{}, bomSeq...), 0xFF, 'x'), fffd + "x"},
		{"partial BOM is invalid", []byte{0xEF, 0xBB}, fffd},
		{"invalid without BOM", []byte("a\xE2\x82"), "a" + fffd},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := UTF8(tt.in); got != tt.want {
				t.Errorf("UTF8(% x) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestHasBOM(t *testing.T) {
	tests := []struct {
		name string
		in   []byte
		want bool
	}{
		{"nil", nil, false},
		{"empty", []byte{}, false},
		{"exact BOM", []byte{0xEF, 0xBB, 0xBF}, true},
		{"BOM and text", []byte("\xEF\xBB\xBFx"), true},
		{"partial BOM", []byte{0xEF, 0xBB}, false},
		{"BOM not first", []byte("x\xEF\xBB\xBF"), false},
		{"UTF-16 BOM", []byte{0xFF, 0xFE}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := HasBOM(tt.in); got != tt.want {
				t.Errorf("HasBOM(% x) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

// UTF8 must not modify its input (callers keep using the bytes).
func TestUTF8DoesNotMutateInput(t *testing.T) {
	in := []byte("\xEF\xBB\xBFa\xFFb")
	cp := append([]byte{}, in...)
	_ = UTF8(in)
	if !bytes.Equal(in, cp) {
		t.Fatalf("input mutated: % x", in)
	}
}
