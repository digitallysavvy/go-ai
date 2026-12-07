package providerutils

import (
	"errors"
	"math"
	"reflect"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// IsNilOption reports whether v is nil or a typed-nil pointer, map, slice, or
// interface. Providers use this to treat typed-nil option values as absent,
// matching TypeScript undefined/null semantics.
func IsNilOption(v interface{}) bool {
	if v == nil {
		return true
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface:
		return rv.IsNil()
	}
	return false
}

// VideoFirstFrameImage returns the first-frame image from opts.FrameImages, or
// nil when none is specified.
func VideoFirstFrameImage(opts *provider.VideoModelV3CallOptions) *provider.VideoModelV3File {
	if opts == nil {
		return nil
	}
	for i := range opts.FrameImages {
		if opts.FrameImages[i].FrameType == provider.VideoFrameTypeFirstFrame {
			return &opts.FrameImages[i].Image
		}
	}
	return nil
}

// VideoLastFrameImage returns the last-frame image from opts.FrameImages, or
// nil when none is specified.
func VideoLastFrameImage(opts *provider.VideoModelV3CallOptions) *provider.VideoModelV3File {
	if opts == nil {
		return nil
	}
	for i := range opts.FrameImages {
		if opts.FrameImages[i].FrameType == provider.VideoFrameTypeLastFrame {
			return &opts.FrameImages[i].Image
		}
	}
	return nil
}

// TruncateTokenCount truncates an optional floating-point wire token count to
// an int, clamping values outside the platform int range instead of
// overflowing.
func TruncateTokenCount(v *float64) *int {
	if v == nil {
		return nil
	}
	f := math.Trunc(*v)
	var n int
	switch {
	case f >= math.MaxInt:
		n = math.MaxInt
	case f <= math.MinInt:
		n = math.MinInt
	default:
		n = int(f)
	}
	return &n
}

// UnixSecondsTimestamp converts a JavaScript-style Unix timestamp in seconds
// to a time.Time, returning the zero time for NaN, Inf, or timestamps outside
// JavaScript's Date range (±8.64e15 ms).
func UnixSecondsTimestamp(created float64) time.Time {
	ms := created * 1000
	if math.IsNaN(ms) || math.IsInf(ms, 0) || math.Abs(ms) > 8.64e15 {
		return time.Time{}
	}
	return time.UnixMilli(int64(ms))
}

// JSONParseFailure wraps err as a *providererrors.JSONParseError for text,
// unwrapping an existing *providererrors.JSONParseError's cause so parse errors
// are not double-wrapped.
func JSONParseFailure(text string, err error) *providererrors.JSONParseError {
	var parseErr *providererrors.JSONParseError
	if errors.As(err, &parseErr) {
		return providererrors.NewJSONParseError(text, parseErr.Cause)
	}
	return providererrors.NewJSONParseError(text, err)
}
