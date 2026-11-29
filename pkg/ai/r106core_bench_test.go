package ai

import (
	"fmt"
	"strings"
	"testing"
)

func r106coreBenchHistory(n int) []interface{} {
	out := make([]interface{}, n)
	for i := range out {
		out[i] = map[string]interface{}{"role": "user", "content": []interface{}{
			map[string]interface{}{"type": "text", "text": "hello world"},
			map[string]interface{}{"type": "tool-call", "input": map[string]interface{}{"a": 1.0, "b": []interface{}{"x", "y"}}},
		}}
	}
	return out
}

func r106coreBenchSchema(n int) map[string]interface{} {
	props := map[string]interface{}{}
	for i := 0; i < n; i++ {
		props[fmt.Sprint("p", i)] = map[string]interface{}{"type": "string", "description": "d"}
	}
	return map[string]interface{}{"type": "object", "properties": props}
}

var r106coreBig = map[string]interface{}{"data": strings.Repeat("QUJD", 5<<20/4), "n": 1.0}

func BenchmarkR106coreCanonicalBig(b *testing.B) {
	b.Run("new", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = canonicalJSON(r106coreBig)
		}
	})
	b.Run("old", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = r106coreOld_canonicalJSON(r106coreBig)
		}
	})
}

func BenchmarkR106coreCanonicalHistory10k(b *testing.B) {
	h := map[string]interface{}{"h": r106coreBenchHistory(10000)}
	b.Run("new", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = canonicalJSON(h)
		}
	})
	b.Run("old", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = r106coreOld_canonicalJSON(h)
		}
	})
}

func BenchmarkR106coreCloneSchema2000(b *testing.B) {
	s := r106coreBenchSchema(2000)
	b.Run("new", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			cloneSchemaMap(s)
		}
	})
	b.Run("old", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			r106coreOld_cloneSchemaMap(s)
		}
	})
}

func BenchmarkR106coreCloneUIHistory10k(b *testing.B) {
	h := r106coreBenchHistory(10000)
	b.Run("new", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			cloneUIValue(h)
		}
	})
	b.Run("old", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			r106coreOld_cloneUIValue(h)
		}
	})
}

func BenchmarkR106coreCloneApprovalBig(b *testing.B) {
	b.Run("new", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			cloneApprovalJSON(r106coreBig)
		}
	})
	b.Run("old", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			r106coreOld_cloneApprovalJSON(r106coreBig)
		}
	})
}

func BenchmarkR106coreCloneChunkSmall(b *testing.B) {
	c := UIMessageChunk{"type": "text-delta", "id": "1", "delta": "hi", "providerMetadata": map[string]interface{}{"x": map[string]interface{}{"y": 1.0}}}
	b.Run("new", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			cloneUIMessageChunk(c)
		}
	})
	b.Run("old", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			r106coreOld_cloneUIMessageChunk(c)
		}
	})
}
