package middleware

import (
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r105streamNew() *simulatedStream {
	return &simulatedStream{result: &types.GenerateResult{Text: "hello world", Content: []types.ContentPart{types.TextContent{Text: "hello world"}}, FinishReason: types.FinishReasonStop}}
}

// Natural end: io.EOF, Err nil; Close after it and twice is harmless and Next
// stays at io.EOF.
func TestR105streamNaturalEndThenClose(t *testing.T) {
	s := r105streamNew()
	n := 0
	for {
		_, err := s.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		n++
	}
	if n == 0 {
		t.Fatal("no chunks")
	}
	if s.Err() != nil || s.Close() != nil || s.Close() != nil {
		t.Fatal("unexpected error")
	}
	if _, err := s.Next(); err != io.EOF {
		t.Fatalf("Next after Close = %v, want io.EOF", err)
	}
}

// Early close, even before the chunks are built: io.EOF, Err nil.
func TestR105streamEarlyClose(t *testing.T) {
	s := r105streamNew()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Next(); err != io.EOF {
		t.Fatalf("Next after Close = %v, want io.EOF", err)
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
}
