//go:build !goexperiment.jsonv2

package ptrloop

// Check is a no-op here: encoding/json counts pointer levels and reports a
// pointer loop itself, so the walk would only cost time.
func Check(any) error { return nil }
