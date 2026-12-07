package providerutils

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

func TestIsNilOption(t *testing.T) {
	var nilPtr *int
	var nilMap map[string]any
	var nilSlice []string
	x := 1
	if !IsNilOption(nil) {
		t.Fatal("nil should be nil")
	}
	if !IsNilOption(nilPtr) || !IsNilOption(nilMap) || !IsNilOption(nilSlice) {
		t.Fatal("typed nils should be nil")
	}
	if IsNilOption(&x) || IsNilOption(map[string]any{}) || IsNilOption([]string{}) || IsNilOption("ok") {
		t.Fatal("non-nil values reported as nil")
	}
}

func TestVideoFrameImages(t *testing.T) {
	opts := &provider.VideoModelV3CallOptions{
		FrameImages: []provider.VideoFrameImage{
			{FrameType: provider.VideoFrameTypeFirstFrame, Image: provider.VideoModelV3File{URL: "https://example.com/first.png"}},
			{FrameType: provider.VideoFrameTypeLastFrame, Image: provider.VideoModelV3File{URL: "https://example.com/last.png"}},
		},
	}
	if got := VideoFirstFrameImage(opts); got == nil || got.URL != "https://example.com/first.png" {
		t.Fatalf("VideoFirstFrameImage = %+v", got)
	}
	if got := VideoLastFrameImage(opts); got == nil || got.URL != "https://example.com/last.png" {
		t.Fatalf("VideoLastFrameImage = %+v", got)
	}
	if VideoFirstFrameImage(nil) != nil || VideoLastFrameImage(nil) != nil {
		t.Fatal("nil opts should return nil")
	}
}

func TestTruncateTokenCount(t *testing.T) {
	if TruncateTokenCount(nil) != nil {
		t.Fatal("nil should return nil")
	}
	v := 42.9
	if got := TruncateTokenCount(&v); got == nil || *got != 42 {
		t.Fatalf("TruncateTokenCount(42.9) = %v, want 42", got)
	}
	big := math.Inf(1)
	if got := TruncateTokenCount(&big); got == nil || *got != math.MaxInt {
		t.Fatalf("TruncateTokenCount(+Inf) = %v, want MaxInt", got)
	}
	neg := math.Inf(-1)
	if got := TruncateTokenCount(&neg); got == nil || *got != math.MinInt {
		t.Fatalf("TruncateTokenCount(-Inf) = %v, want MinInt", got)
	}
}

func TestUnixSecondsTimestamp(t *testing.T) {
	if !UnixSecondsTimestamp(math.NaN()).IsZero() || !UnixSecondsTimestamp(math.Inf(1)).IsZero() || !UnixSecondsTimestamp(1e15).IsZero() {
		t.Fatal("out-of-range timestamps should return zero time")
	}
	want := time.UnixMilli(1700000000000)
	if got := UnixSecondsTimestamp(1700000000); !got.Equal(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestJSONParseFailure(t *testing.T) {
	root := errors.New("syntax error")
	inner := providererrors.NewJSONParseError("old", root)
	got := JSONParseFailure("raw", inner)
	if got.Text != "raw" || !errors.Is(got.Cause, root) {
		t.Fatalf("got Text=%q Cause=%v", got.Text, got.Cause)
	}
	got2 := JSONParseFailure("raw2", root)
	if got2.Text != "raw2" || !errors.Is(got2.Cause, root) {
		t.Fatalf("got2 Text=%q Cause=%v", got2.Text, got2.Cause)
	}
}
