package ai

import (
	"context"
	"runtime"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// growTextAllocBytes is the bytes f allocates, the least of a few runs.
func growTextAllocBytes(f func()) uint64 {
	var best uint64
	for i := 0; i < 3; i++ {
		var m0, m1 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m0)
		f()
		runtime.ReadMemStats(&m1)
		if n := m1.TotalAlloc - m0.TotalAlloc; i == 0 || n < best {
			best = n
		}
	}
	return best
}

// TestStreamedTextGrowsInLinearMemory: a text block and the partial-output
// tracker gain one delta at a time. Appending with cur + add copied the
// whole text per delta (4,000 deltas of 10 bytes: about 80 MB for a 40 KB
// text, and the copies are what a stream reader sees as heap while the
// producer runs); growing it in a buffer costs a few times the text.
func TestStreamedTextGrowsInLinearMemory(t *testing.T) {
	const deltas = 4000
	const delta = "abcdefghij"
	want := strings.Repeat(delta, deltas)
	limit := uint64(64 * len(want)) // linear: the buffer, its growth, the parts boxed per delta

	t.Run("text block", func(t *testing.T) {
		var got string
		n := growTextAllocBytes(func() {
			var b blockContent
			parts := b.openText(nil, "t1", nil)
			for i := 0; i < deltas; i++ {
				parts = b.textDelta(parts, "t1", delta, nil)
			}
			parts = b.closeText(parts, "t1", nil, nil)
			got = parts[0].(types.TextContent).Text
		})
		if got != want {
			t.Fatalf("text = %d bytes, want %d", len(got), len(want))
		}
		if n > limit {
			t.Fatalf("%d deltas allocated %d bytes for a %d byte text, want at most %d", deltas, n, len(want), limit)
		}
	})
	t.Run("reasoning block", func(t *testing.T) {
		var got string
		n := growTextAllocBytes(func() {
			var b blockContent
			parts := b.openReasoning(nil, "r1", nil)
			for i := 0; i < deltas; i++ {
				parts = b.reasoningDelta(parts, "r1", delta, nil)
			}
			parts = b.closeReasoning(parts, "r1", nil)
			got = parts[0].(types.ReasoningContent).Text
		})
		if got != want {
			t.Fatalf("text = %d bytes, want %d", len(got), len(want))
		}
		if n > limit {
			t.Fatalf("%d deltas allocated %d bytes for a %d byte text, want at most %d", deltas, n, len(want), limit)
		}
	})
	t.Run("partial output tracker", func(t *testing.T) {
		spec := TextOutput().(outputProcessor)
		var got string
		n := growTextAllocBytes(func() {
			var tr partialOutputTracker
			for i := 0; i < deltas; i++ {
				if _, _, err := tr.observe(context.Background(), spec, provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: delta}); err != nil {
					t.Fatal(err)
				}
			}
			got = tr.text
		})
		if got != want {
			t.Fatalf("text = %d bytes, want %d", len(got), len(want))
		}
		if n > limit {
			t.Fatalf("%d deltas allocated %d bytes for a %d byte text, want at most %d", deltas, n, len(want), limit)
		}
	})
}

// TestGrowTextKeepsEarlierTexts: every text growText returned stays as it
// was while the text grows, and a text replaced elsewhere is extended from
// its own value, never from the buffer of the old one.
func TestGrowTextKeepsEarlierTexts(t *testing.T) {
	var acc *strings.Builder
	var seen []string
	cur := ""
	for i := 0; i < 200; i++ {
		cur = growText(&acc, cur, string(rune('a'+i%26)))
		seen = append(seen, cur)
	}
	for i, s := range seen {
		if len(s) != i+1 || (i > 0 && s[:i] != seen[i-1]) {
			t.Fatalf("text %d changed: %q", i, s)
		}
	}
	if got := growText(&acc, cur, ""); got != cur {
		t.Fatalf("an empty delta changed the text")
	}
	// replaced elsewhere: same length, other content
	other := strings.Repeat("z", len(cur))
	if got := growText(&acc, other, "!"); got != other+"!" {
		t.Fatalf("extended a replaced text from the old buffer: %q", got[len(got)-5:])
	}
	if seen[len(seen)-1] != cur {
		t.Fatal("extending a replaced text changed an earlier text")
	}
	// an earlier text extended again starts its own buffer
	early := seen[10]
	if got := growText(&acc, early, "?"); got != early+"?" {
		t.Fatalf("extending an earlier text = %q", got)
	}
	if seen[11][:11] != early || seen[11] == early+"?" {
		t.Fatal("extending an earlier text wrote into a later one")
	}
}
