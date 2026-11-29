package replicate

import (
	"io"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r105streamNew() *replicateStream {
	return &replicateStream{result: &types.GenerateResult{Text: strings.Repeat("abcdefghij", 5), FinishReason: types.FinishReasonStop}}
}

// Natural end: finish chunk then io.EOF, Err nil; Close after it and twice is
// harmless and Next stays at io.EOF.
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
	if n != 6 { // 5 text chunks and the finish chunk
		t.Fatalf("chunks = %d, want 6", n)
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Next(); err != io.EOF {
		t.Fatalf("Next after Close = %v, want io.EOF", err)
	}
}

// Early close: io.EOF at once (no finish chunk), Err nil.
func TestR105streamEarlyClose(t *testing.T) {
	s := r105streamNew()
	if _, err := s.Next(); err != nil {
		t.Fatal(err)
	}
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
