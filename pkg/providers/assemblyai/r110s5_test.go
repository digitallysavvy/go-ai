package assemblyai

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// 'should escape control characters in warnings about caller values'
func TestR110s5SpeechWarningsEscapeCallerValues(t *testing.T) {
	_, res := portprovcSpeechBody(t, nil, provider.SpeechGenerateOptions{
		Text:         "Hello, world!",
		OutputFormat: "opus\nAI SDK Warning: forged speech option line",
		Language:     "ja\nAI SDK Warning: forged speech option line",
	})
	var details []string
	for _, w := range res.Warnings {
		details = append(details, w.Details)
	}
	want := []string{
		`Unknown output format "opus\u000aAI SDK Warning: forged speech option line". Falling back to mp3. Use providerOptions.assemblyai to configure encoding, container, and sampleRate directly.`,
		`AssemblyAI text-to-speech does not support language "ja\u000aAI SDK Warning: forged speech option line" (supported: de, en, es, fr, it, pt). The language option was ignored.`,
	}
	if !reflect.DeepEqual(details, want) {
		t.Fatalf("details = %q", details)
	}
}

func TestR110s5ToWarningText(t *testing.T) {
	cases := map[string]string{
		"empty":          "",
		"plain":          "mp3 wav ünï 日本 😀",
		"nul":            "a\x00b",
		"c0 low":         "a\x01\x1fb",
		"tab cr lf":      "a\t\r\nb",
		"del":            "a\x7fb",
		"c1":             "a\u0080\u0085\u009fb",
		"line sep":       "a\u2028b",
		"para sep":       "a\u2029b",
		"edge not ctl":   "\u00a0\u00a1\u2027\u202a ",
		"invalid utf8":   "a\xff\xc3b\xe2\x80",
		"invalid + ctl":  "\xff\n\xfe",
		"escape literal": `a\u000ab`,
	}
	want := map[string]string{
		"empty":          "",
		"plain":          "mp3 wav ünï 日本 😀",
		"nul":            `a\u0000b`,
		"c0 low":         `a\u0001\u001fb`,
		"tab cr lf":      `a\u0009\u000d\u000ab`,
		"del":            `a\u007fb`,
		"c1":             `a\u0080\u0085\u009fb`,
		"line sep":       "a\\u2028b",
		"para sep":       "a\\u2029b",
		"edge not ctl":   "\u00a0\u00a1\u2027\u202a ",
		"invalid utf8":   "a\xff\xc3b\xe2\x80",
		"invalid + ctl":  "\xff\\u000a\xfe",
		"escape literal": `a\u000ab`,
	}
	for name, in := range cases {
		if got := toWarningText(in); got != want[name] {
			t.Errorf("%s: toWarningText(%q) = %q, want %q", name, in, got, want[name])
		}
	}
	// Every rune of the three classes is escaped; no other rune is touched.
	for r := rune(0); r <= 0x10ffff; r++ {
		if r >= 0xd800 && r <= 0xdfff {
			continue
		}
		in := "x" + string(r) + "y"
		got := toWarningText(in)
		if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			if w := fmt.Sprintf(`x\u%04xy`, r); got != w {
				t.Fatalf("U+%04X: %q, want %q", r, got, w)
			}
		} else if got != in {
			t.Fatalf("U+%04X changed: %q", r, got)
		}
	}
}

func TestR110s5ToWarningTextLinear(t *testing.T) {
	big := strings.Repeat("a\nb", 350000) // about 1 MB
	start := time.Now()
	got := toWarningText(big)
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
	if want := strings.Repeat(`a\u000ab`, 350000); got != want {
		t.Fatal("wrong output")
	}
	plain := strings.Repeat("x", 1<<20)
	if toWarningText(plain) != plain {
		t.Fatal("plain changed")
	}
}

// Every warning text stays byte-identical for plain values.
func TestR110s5PlainWarningsUnchanged(t *testing.T) {
	_, res := portprovcSpeechBody(t, nil, provider.SpeechGenerateOptions{
		Text: "x", OutputFormat: "ogg-vorbis", Language: "ja",
	})
	if len(res.Warnings) != 2 {
		t.Fatalf("warnings = %+v", res.Warnings)
	}
	if got, want := res.Warnings[0].Details, `Unknown output format "ogg-vorbis". Falling back to mp3. Use providerOptions.assemblyai to configure encoding, container, and sampleRate directly.`; got != want {
		t.Fatalf("got %q", got)
	}
	if got, want := res.Warnings[1].Details, `AssemblyAI text-to-speech does not support language "ja" (supported: de, en, es, fr, it, pt). The language option was ignored.`; got != want {
		t.Fatalf("got %q", got)
	}
	_ = context.Background
}
