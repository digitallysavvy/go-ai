package telemetry

import (
	"encoding/base64"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func r116vrnMeasure(name string, v interface{}) {
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	t0 := time.Now()
	out, ch := redactBody(v)
	d := time.Since(t0)
	runtime.ReadMemStats(&m1)
	_ = out
	fmt.Printf("COST %-28s changed=%-5v %8.1f ms  alloc %7.1f MB\n", name, ch, float64(d.Microseconds())/1000, float64(m1.TotalAlloc-m0.TotalAlloc)/1e6)
}

func TestR116verifyredactnormalCost(t *testing.T) {
	if os.Getenv("R116_COST") == "" {
		t.Skip("measurement only")
	}
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 5<<20)...)
	jpg := append([]byte("\xff\xd8\xff\xe0"), make([]byte, 5<<20)...)
	b64png := base64.StdEncoding.EncodeToString(png)
	b64pdf := base64.StdEncoding.EncodeToString(append([]byte("%PDF-1.4\n"), []byte(strings.Repeat("hello world stream\n", 5<<20/19))...))
	msgs := make([]interface{}, 2000)
	for i := range msgs {
		msgs[i] = map[string]interface{}{"role": "user", "content": strings.Repeat("hello ", 50)}
	}
	big := make([]byte, 50<<20)
	for i := range big {
		big[i] = byte(i * 7)
	}
	r116vrnMeasure("png []byte 5MB", png)
	r116vrnMeasure("jpg []byte 5MB", jpg)
	r116vrnMeasure("random []byte 50MB", big)
	r116vrnMeasure("b64 png string 5MB root", b64png)
	r116vrnMeasure("b64 png named root", r116vrnNamedStr(b64png))
	r116vrnMeasure("b64 pdf string 5MB root", b64pdf)
	r116vrnMeasure("b64 png in map", map[string]interface{}{"model": "m", "image": b64png})
	r116vrnMeasure("b64 png in list", []interface{}{b64png})
	r116vrnMeasure("[]byte png in map", map[string]interface{}{"model": "m", "image": png})
	r116vrnMeasure("[]byte png in list", []interface{}{png})
	r116vrnMeasure("2000 msgs map", map[string]interface{}{"model": "m", "messages": msgs})
	r116vrnMeasure("2000 msgs +tools", map[string]interface{}{"model": "m", "messages": msgs, "tools": []interface{}{map[string]interface{}{"type": "function"}}})
	text := `{"model":"m","messages":[` + strings.Repeat(`{"role":"user","content":"hello world"},`, 50<<20/40) + `{"role":"user","content":"x"}]}`
	r116vrnMeasure("50MB json text", text)
	r116vrnMeasure("50MB json []byte", []byte(text))
	r116vrnMeasure("5MB b64 text in SSE", "data: "+`{"b":"`+b64png+`"}`+"\n\n")
	r116vrnMeasure("50MB plain text", strings.Repeat("lorem ipsum ", 50<<20/12))
}

// Binary bodies are never decoded or line-split: a 5 MB base64 image string and
// a 20 MB binary []byte cost (almost) no allocation, and a base64 image inside
// a list stays within a small multiple of its size (the view and the tree).
// Allocation is counted (TotalAlloc), not time.
func TestR116verifyredactnormalBinaryBodiesAreCheap(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 5<<20)...)
	b64 := base64.StdEncoding.EncodeToString(png)
	random := make([]byte, 20<<20)
	for i := range random {
		random[i] = byte(i*7 + i>>8)
	}
	alloc := func(v interface{}) uint64 {
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		out, ch := redactBody(v)
		runtime.ReadMemStats(&m1)
		if ch {
			t.Fatalf("binary body changed: %T", out)
		}
		return m1.TotalAlloc - m0.TotalAlloc
	}
	if n := alloc(b64); n > 1<<20 {
		t.Errorf("base64 image string at the root: %d bytes allocated", n)
	}
	if n := alloc(random); n > 1<<20 {
		t.Errorf("binary []byte: %d bytes allocated", n)
	}
	if n := alloc(png); n > 1<<20 {
		t.Errorf("png []byte: %d bytes allocated", n)
	}
	if n := alloc([]interface{}{b64}); n > uint64(8*len(b64)) {
		t.Errorf("base64 image in a list: %d bytes allocated for %d", n, len(b64))
	}
}
