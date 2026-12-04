package telemetry

// callCaller runs fn, code of a caller's value (a callback, a method such as
// MarshalJSON, Error or Unwrap), on a helper goroutine and reports whether it
// returned. A panic and runtime.Goexit both end the helper without completing:
// recover alone does not stop Goexit, which would end the goroutine of the
// caller of this function (often one the SDK started). Used wherever telemetry
// runs a caller's code on the firing goroutine.
func callCaller(fn func()) (completed bool) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = recover() }()
		fn()
		completed = true
	}()
	<-done
	return completed
}
