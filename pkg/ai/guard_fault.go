package ai

import "github.com/digitallysavvy/go-ai/pkg/internal/guard"

// faultErr converts the fault a guard.Go done callback receives into an error
// (nil for a normal end). It exists so that a nil *guard.Fault never becomes a
// non-nil error value.
func faultErr(f *guard.Fault) error {
	if f == nil {
		return nil
	}
	return f
}
