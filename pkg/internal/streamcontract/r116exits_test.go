package streamcontract

import (
	"bufio"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
)

// refStream is a minimal line-framed stream with the documented exit
// behaviour: sticky terminal error, Next after Close fails, Close idempotent.
type refStream struct {
	mu     sync.Mutex
	r      *bufio.Reader
	src    io.ReadCloser
	err    error
	closed bool
}

func (s *refStream) Next() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return io.EOF
	}
	if s.err != nil {
		e := s.err
		s.mu.Unlock()
		return e
	}
	s.mu.Unlock()
	line, err := s.r.ReadString('\n')
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return io.EOF
	}
	if err != nil {
		if errors.Is(err, io.EOF) && line == "" {
			s.err = io.EOF
		} else if errors.Is(err, io.EOF) {
			s.err = io.ErrUnexpectedEOF
		} else {
			s.err = err
		}
		return s.err
	}
	if strings.HasPrefix(line, "bad") {
		return nil
	}
	return nil
}

func (s *refStream) Close() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	return s.src.Close()
}

// TestR116ExitsReferenceStream runs the exit-event table over a reference
// stream: the helper itself must pass a correct stream (the provider packages
// run it over their own types).
func TestR116ExitsReferenceStream(t *testing.T) {
	RunExits(t, "refStream", ExitsConfig{Frame: "frame\n", Cut: "fra", Malformed: "bad\n"},
		func(t *testing.T, src io.ReadCloser) ExitsSubject {
			s := &refStream{r: bufio.NewReader(src), src: src}
			return ExitsSubject{Subject: Subject{Next: s.Next, Close: s.Close, Err: func() error { s.mu.Lock(); defer s.mu.Unlock(); return s.err }}}
		})
}
