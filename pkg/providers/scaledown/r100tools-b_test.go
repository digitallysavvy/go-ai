package scaledown

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// A span reported beyond 2^31 is compared as an exact number, as JS does
// (TS convertScaleDownExtractionSource): it is past every text part, so it
// cites the file part when the OCR text contains the value. A 32-bit int
// conversion would wrap both offsets and drop the source.
func TestR100toolsbExtractionSourceOffsetsBeyondInt32(t *testing.T) {
	state := []provider.DecisionStatePart{
		{Type: "text", Text: "ab"},
		{Type: "file"},
	}
	ocr := "xx ab xx"
	start, end := float64(1<<32), float64(1<<32+2)
	got := convertExtractionSource(scaledownExtractionEntity{Text: "ab", Start: &start, End: &end}, state, &ocr)
	if got == nil || got.Type != provider.ExtractionSourceFile || got.Part != 1 {
		t.Fatalf("source = %+v, want the file part", got)
	}

	// A large exact JS integer.
	big := float64(1 << 50)
	bigEnd := big + 2
	got = convertExtractionSource(scaledownExtractionEntity{Text: "ab", Start: &big, End: &bigEnd}, state, &ocr)
	if got == nil || got.Type != provider.ExtractionSourceFile {
		t.Fatalf("large offsets: source = %+v, want the file part", got)
	}

	// A length mismatch stays rejected.
	short := float64(1<<32 + 1)
	if got := convertExtractionSource(scaledownExtractionEntity{Text: "ab", Start: &start, End: &short}, state, &ocr); got != nil {
		t.Fatalf("length mismatch: source = %+v, want nil", got)
	}
}
