package cycleguard

import (
	"fmt"
	"strings"
	"testing"
)

func r106coreMessages(n int) interface{} {
	out := make([]interface{}, n)
	for i := range out {
		out[i] = map[string]interface{}{"role": "user", "content": []interface{}{
			map[string]interface{}{"type": "text", "text": "hello world"},
			map[string]interface{}{"type": "tool-call", "input": map[string]interface{}{"a": 1.0, "b": []interface{}{"x", "y"}}},
		}}
	}
	return out
}

func BenchmarkR106coreHasCycleMessages10k(b *testing.B) {
	v := r106coreMessages(10000)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		HasCycle(v)
	}
}

func BenchmarkR106coreHasCycleString5MB(b *testing.B) {
	v := map[string]interface{}{"data": strings.Repeat("QUJD", 5<<20/4)}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		HasCycle(v)
	}
}

func BenchmarkR106coreHasCycleBytes5MB(b *testing.B) {
	v := map[string]interface{}{"data": make([]byte, 5<<20)}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		HasCycle(v)
	}
}

func BenchmarkR106coreHasCycleFloats100k(b *testing.B) {
	v := map[string]interface{}{"embedding": make([]float64, 100000)}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		HasCycle(v)
	}
}

func BenchmarkR106coreHasCycleProps2000(b *testing.B) {
	m := map[string]interface{}{}
	for i := 0; i < 2000; i++ {
		m[fmt.Sprint("p", i)] = map[string]interface{}{"type": "string"}
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		HasCycle(m)
	}
}
