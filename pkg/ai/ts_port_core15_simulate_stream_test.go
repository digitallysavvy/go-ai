package ai

import (
	"errors"
	"io"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Ports of the four simulate-readable-stream.test.ts cases (ai@7.0.187) that
// need initial/chunk delay options, null (skipped) delays and the injectable
// delay (TS _internal.delay; here the unexported internalDelay field, called
// with the delay before each chunk, nil for a skipped one). TS delays in ms
// are time.Duration.
func tsPC15Delays(t *testing.T, opts SimulateReadableStreamOptions) []*time.Duration {
	t.Helper()
	var got []*time.Duration
	opts.Chunks = []provider.StreamChunk{{Text: "1"}, {Text: "2"}, {Text: "3"}}
	opts.internalDelay = func(d *time.Duration) {
		if d == nil {
			got = append(got, nil)
			return
		}
		v := *d
		got = append(got, &v)
	}
	stream := SimulateReadableStreamWithOptions(opts)
	n := 0
	for {
		if _, err := stream.Next(); err != nil {
			if !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			break
		}
		n++
	}
	if n != 3 {
		t.Fatalf("read %d chunks, want 3", n)
	}
	return got
}

func tsPC15Ms(ms ...int) []*time.Duration {
	out := make([]*time.Duration, len(ms))
	for i, m := range ms {
		if m < 0 { // null
			continue
		}
		d := time.Duration(m) * time.Millisecond
		out[i] = &d
	}
	return out
}

func TestTSPortCore15_SimulateReadableStreamDelays(t *testing.T) {
	cases := []struct {
		name string
		opts SimulateReadableStreamOptions
		want []*time.Duration
	}{
		// TS: packages/ai/src/util/simulate-readable-stream.test.ts :: simulateReadableStream > should respect the chunkDelayInMs setting
		{"should respect the chunkDelayInMs setting", SimulateReadableStreamOptions{InitialDelay: 500 * time.Millisecond, ChunkDelay: 100 * time.Millisecond}, tsPC15Ms(500, 100, 100)},
		// TS: packages/ai/src/util/simulate-readable-stream.test.ts :: simulateReadableStream > should skip all delays when both delay settings are null
		{"should skip all delays when both delay settings are null", SimulateReadableStreamOptions{SkipInitialDelay: true, SkipChunkDelay: true}, tsPC15Ms(-1, -1, -1)},
		// TS: packages/ai/src/util/simulate-readable-stream.test.ts :: simulateReadableStream > should apply chunk delays but skip initial delay when initialDelayInMs is null
		{"should apply chunk delays but skip initial delay when initialDelayInMs is null", SimulateReadableStreamOptions{SkipInitialDelay: true, ChunkDelay: 100 * time.Millisecond}, tsPC15Ms(-1, 100, 100)},
		// TS: packages/ai/src/util/simulate-readable-stream.test.ts :: simulateReadableStream > should apply initial delay but skip chunk delays when chunkDelayInMs is null
		{"should apply initial delay but skip chunk delays when chunkDelayInMs is null", SimulateReadableStreamOptions{InitialDelay: 500 * time.Millisecond, SkipChunkDelay: true}, tsPC15Ms(500, -1, -1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tsPC15Delays(t, tc.opts); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("delays = %v, want %v", tsPC15Fmt(got), tsPC15Fmt(tc.want))
			}
		})
	}
}

func tsPC15Fmt(ds []*time.Duration) []string {
	out := make([]string, len(ds))
	for i, d := range ds {
		if d == nil {
			out[i] = "null"
		} else {
			out[i] = d.String()
		}
	}
	return out
}
