package ai

import "testing"

// r106integChunks are realistic per-chunk inputs of cloneUIMessageChunk: a
// text delta carrying provider metadata as OpenAI / Anthropic streams send it,
// and a data part (the per-chunk caller, upsertDataPart).
func r106integChunks() map[string]UIMessageChunk {
	return map[string]UIMessageChunk{
		"textDelta": {
			"type": "text-delta", "id": "msg_0123456789abcdef", "delta": "Hello, here is the next part of the answer ",
			"providerMetadata": map[string]interface{}{
				"openai":    map[string]interface{}{"itemId": "msg_0123456789abcdef0123456789", "logprobs": []interface{}{}},
				"anthropic": map[string]interface{}{"cacheCreationInputTokens": 0.0, "stopSequence": nil},
			},
		},
		"data": {
			"type": "data-weather", "id": "w1",
			"data": map[string]interface{}{
				"city": "Berlin", "status": "loading", "temps": []interface{}{12.5, 13.0, 14.25},
				"meta": map[string]interface{}{"source": "api", "attempt": 1.0},
			},
		},
	}
}

func BenchmarkR106integCloneChunk(b *testing.B) {
	for name, c := range r106integChunks() {
		b.Run(name+"/new", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				cloneUIMessageChunk(c)
			}
		})
		b.Run(name+"/old", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				r106coreOld_cloneUIMessageChunk(c)
			}
		})
	}
}
