//go:build goexperiment.jsonv2

package ptrloop

// Check is Find on a Go release whose encoding/json cannot stop on a pointer
// loop (Go 1.27, or any release built with GOEXPERIMENT=jsonv2); call it
// before encoding a value a caller built.
func Check(v any) error { return Find(v) }
