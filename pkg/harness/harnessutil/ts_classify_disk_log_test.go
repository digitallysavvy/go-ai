package harnessutil

import (
	"encoding/json"
	"strings"
	"testing"
)

// Ports classify-disk-log.test.ts (the TS `line` helper is JSON.stringify).
func tsDiskLine(obj map[string]any) string {
	b, _ := json.Marshal(obj)
	return string(b)
}

// TS: packages/harness/src/utils/classify-disk-log.test.ts :: classifyDiskLog > returns rerun for absent logs
func TestTSClassifyDiskLogAbsent(t *testing.T) {
	// null and undefined are both a nil pointer in Go.
	for _, raw := range []*string{nil, strPtr(""), strPtr("   \n  \n")} {
		if got := ClassifyDiskLog(raw); got != DiskLogRerun {
			t.Errorf("ClassifyDiskLog(%v) = %q, want rerun", raw, got)
		}
	}
}

// TS: packages/harness/src/utils/classify-disk-log.test.ts :: classifyDiskLog > returns replay when the last event is a finish
func TestTSClassifyDiskLogReplayOnFinish(t *testing.T) {
	log := strings.Join([]string{
		tsDiskLine(map[string]any{"type": "text-delta", "id": "m", "delta": "hi", "seq": 1}),
		tsDiskLine(map[string]any{"type": "finish", "seq": 2}),
	}, "\n")
	if got := ClassifyDiskLog(&log); got != DiskLogReplay {
		t.Fatal(got)
	}
}

// TS: packages/harness/src/utils/classify-disk-log.test.ts :: classifyDiskLog > tolerates a trailing newline
func TestTSClassifyDiskLogTrailingNewline(t *testing.T) {
	log := tsDiskLine(map[string]any{"type": "finish", "seq": 1}) + "\n"
	if got := ClassifyDiskLog(&log); got != DiskLogReplay {
		t.Fatal(got)
	}
}

// TS: packages/harness/src/utils/classify-disk-log.test.ts :: classifyDiskLog > returns rerun when the turn ended mid-stream (no finish)
func TestTSClassifyDiskLogMidStream(t *testing.T) {
	log := strings.Join([]string{
		tsDiskLine(map[string]any{"type": "text-delta", "id": "m", "delta": "one", "seq": 1}),
		tsDiskLine(map[string]any{"type": "text-delta", "id": "m", "delta": "two", "seq": 2}),
	}, "\n")
	if got := ClassifyDiskLog(&log); got != DiskLogRerun {
		t.Fatal(got)
	}
}

// TS: packages/harness/src/utils/classify-disk-log.test.ts :: classifyDiskLog > returns rerun when the last line is a non-finish event
func TestTSClassifyDiskLogLastLineNotFinish(t *testing.T) {
	log := strings.Join([]string{
		tsDiskLine(map[string]any{"type": "finish", "seq": 1}),
		tsDiskLine(map[string]any{"type": "text-delta", "id": "m", "delta": "late", "seq": 2}),
	}, "\n")
	if got := ClassifyDiskLog(&log); got != DiskLogRerun {
		t.Fatal(got)
	}
}

// TS: packages/harness/src/utils/classify-disk-log.test.ts :: classifyDiskLog > returns rerun when the last line is corrupt
func TestTSClassifyDiskLogCorruptLastLine(t *testing.T) {
	log := tsDiskLine(map[string]any{"type": "finish", "seq": 1}) + "\n{not json"
	if got := ClassifyDiskLog(&log); got != DiskLogRerun {
		t.Fatal(got)
	}
}
