package telemetry

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Hot path: a body or tools list with no credential (the common event). The
// same file runs on the base commit for the before / after numbers.

func rnBenchBody(n int) map[string]any {
	msgs := make([]any, n)
	for i := range msgs {
		msgs[i] = map[string]any{"role": "user", "content": strings.Repeat("hello <world> ", 20) + fmt.Sprint(i)}
	}
	return map[string]any{"model": "m", "temperature": 0.5, "messages": msgs}
}

type rnBenchTyped struct {
	Model    string           `json:"model"`
	Messages []map[string]any `json:"messages"`
}

func BenchmarkR116rnBodyMap(b *testing.B) {
	body := rnBenchBody(50)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		redactBody(body)
	}
}

func BenchmarkR116rnBodyTyped(b *testing.B) {
	m := rnBenchBody(50)
	var typed rnBenchTyped
	_ = json.Unmarshal(rnEnc(m), &typed)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		redactBody(&typed)
	}
}

func BenchmarkR116rnBodyText(b *testing.B) {
	text := string(rnEnc(rnBenchBody(50)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		redactBody(text)
	}
}

func BenchmarkR116rnBodyListOfText(b *testing.B) {
	text := string(rnEnc(rnBenchBody(50)))
	body := []any{text, text}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		redactBody(body)
	}
}

type rnBenchEvent struct {
	Tools   []types.Tool
	Request types.StepRequest
}

func BenchmarkR116rnEventTools(b *testing.B) {
	tools := make([]types.Tool, 8)
	for i := range tools {
		tools[i] = types.Tool{Name: fmt.Sprint("t", i), Description: "does a thing", Parameters: map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "string"}}}}
	}
	ev := rnBenchEvent{Tools: tools, Request: types.StepRequest{Body: rnBenchBody(50)}}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		redactCredentials(ev)
	}
}

func BenchmarkR116rnBody5MB(b *testing.B) {
	body := map[string]any{"model": "m", "data": make([]byte, 5<<20)}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		redactBody(body)
	}
}
