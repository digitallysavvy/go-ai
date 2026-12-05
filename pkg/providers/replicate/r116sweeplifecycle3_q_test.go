package replicate

import (
	"io"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116 sweep-lifecycle3 (Q): replicateStream replays a finished
// prediction from memory: no goroutine, no source, no waiter. The cells close
// at every position of the replay and assert the terminal state.

func TestR116SL3QReplicateStreamCloseAtEveryPosition(t *testing.T) {
	texts := map[string]string{"empty": "", "short": "abc", "ten": "0123456789", "long": strings.Repeat("abcdefghij", 5), "multibyte": strings.Repeat("héllo wörld ", 5)}
	for name, text := range texts {
		total := 0
		{
			s := &replicateStream{result: &types.GenerateResult{Text: text, FinishReason: types.FinishReasonStop}}
			for {
				if _, err := s.Next(); err != nil {
					break
				}
				total++
			}
		}
		for k := 0; k <= total+1; k++ {
			s := &replicateStream{result: &types.GenerateResult{Text: text, FinishReason: types.FinishReasonStop}}
			for i := 0; i < k; i++ {
				_, _ = s.Next()
			}
			for i := 0; i < 3; i++ {
				if err := s.Close(); err != nil {
					t.Fatalf("%s/%d: Close #%d = %v", name, k, i, err)
				}
			}
			for i := 0; i < 3; i++ {
				if c, err := s.Next(); err != io.EOF || c != nil {
					t.Fatalf("%s/%d: Next after Close = %v, %v, want nil, io.EOF", name, k, c, err)
				}
			}
			if err := s.Err(); err != nil {
				t.Fatalf("%s/%d: Err = %v", name, k, err)
			}
		}
		// natural end: one finish chunk, then io.EOF for ever
		s := &replicateStream{result: &types.GenerateResult{Text: text, FinishReason: types.FinishReasonStop}}
		finishes := 0
		for i := 0; i < total; i++ {
			c, err := s.Next()
			if err != nil {
				t.Fatalf("%s: Next #%d: %v", name, i, err)
			}
			if c.Type == "finish" {
				finishes++
			}
		}
		if finishes != 1 {
			t.Fatalf("%s: %d finish chunks, want 1", name, finishes)
		}
		for i := 0; i < 3; i++ {
			if c, err := s.Next(); err != io.EOF || c != nil {
				t.Fatalf("%s: Next after the end = %v, %v", name, c, err)
			}
		}
	}
}

func TestR116SL3QReplicateStreamContract(t *testing.T) {
	streamcontract.Run(t, "replicateStream", func(t *testing.T) streamcontract.Subject {
		s := &replicateStream{result: &types.GenerateResult{Text: strings.Repeat("abcdefghij", 200), FinishReason: types.FinishReasonStop}}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Finite: true}
	})
}
