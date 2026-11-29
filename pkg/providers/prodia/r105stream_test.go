package prodia

import (
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func r105streamNew() *prodiaTextStream {
	return &prodiaTextStream{chunks: []*provider.StreamChunk{
		{Type: provider.ChunkTypeText, Text: "a"},
		{Type: provider.ChunkTypeText, Text: "b"},
	}}
}

// Natural end: io.EOF, Err nil; Close after it and twice is harmless.
func TestR105streamNaturalEndThenClose(t *testing.T) {
	s := r105streamNew()
	for i := 0; i < 2; i++ {
		if _, err := s.Next(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Next(); err != io.EOF {
		t.Fatalf("Next at the end = %v, want io.EOF", err)
	}
	if s.Err() != nil || s.Close() != nil || s.Close() != nil {
		t.Fatal("unexpected error")
	}
	if _, err := s.Next(); err != io.EOF {
		t.Fatalf("Next after Close = %v, want io.EOF", err)
	}
}

// Early close: io.EOF with chunks left, Err nil.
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
