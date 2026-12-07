package ai

import (
	"errors"
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r105streamBase struct {
	chunks []provider.StreamChunk
	err    error
	closes int
}

func (b *r105streamBase) Next() (*provider.StreamChunk, error) {
	if len(b.chunks) == 0 {
		return nil, io.EOF
	}
	c := b.chunks[0]
	b.chunks = b.chunks[1:]
	return &c, nil
}
func (b *r105streamBase) Err() error   { return b.err }
func (b *r105streamBase) Close() error { b.closes++; return nil }

func r105streamPrefix(texts ...string) []provider.StreamChunk {
	var out []provider.StreamChunk
	for _, t := range texts {
		out = append(out, provider.StreamChunk{Type: provider.ChunkTypeText, Text: t})
	}
	return out
}

// After Close the prefix is skipped and Next delegates to the base stream,
// exactly as when Close set index to len(prefix); Err is the base's.
func TestR105streamPrefixedCloseSkipsPrefixAndDelegates(t *testing.T) {
	want := errors.New("base err")
	base := &r105streamBase{chunks: r105streamPrefix("base"), err: want}
	s := &prefixedTextStream{prefix: r105streamPrefix("p1", "p2"), base: base}
	if c, err := s.Next(); err != nil || c.Text != "p1" {
		t.Fatalf("first chunk %v %v", c, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil { // twice
		t.Fatal(err)
	}
	if c, err := s.Next(); err != nil || c.Text != "base" {
		t.Fatalf("Next after Close = %v %v, want the base chunk", c, err)
	}
	if _, err := s.Next(); err != io.EOF {
		t.Fatalf("Next = %v, want io.EOF", err)
	}
	if s.Err() != want {
		t.Fatalf("Err = %v, want the base's", s.Err())
	}
	if base.closes != 2 {
		t.Fatalf("base closed %d times, want 2 (each Close delegates)", base.closes)
	}
}

// Without a base stream, Close ends the prefix with io.EOF and Err is nil.
func TestR105streamPrefixedNoBaseClose(t *testing.T) {
	s := &prefixedTextStream{prefix: r105streamPrefix("p1", "p2")}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Next(); err != io.EOF {
		t.Fatalf("Next after Close = %v, want io.EOF", err)
	}
	if s.Err() != nil {
		t.Fatal(s.Err())
	}
}

// Natural end: prefix, then base chunks, then io.EOF.
func TestR105streamPrefixedNaturalEnd(t *testing.T) {
	s := &prefixedTextStream{prefix: r105streamPrefix("p1"), base: &r105streamBase{chunks: r105streamPrefix("b1")}}
	var got []string
	for {
		c, err := s.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, c.Text)
	}
	if len(got) != 2 || got[0] != "p1" || got[1] != "b1" {
		t.Fatalf("chunks %v", got)
	}
}
