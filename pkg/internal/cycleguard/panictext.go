package cycleguard

// PanicText is Sprint for a recovered panic value, safe against a value whose
// String / Error / Format method itself panics or calls runtime.Goexit: fmt
// recovers a panic from such a method but not Goexit, which would end the
// goroutine that is recovering (an SDK goroutine, with its caller waiting on
// it). The text is made on a helper goroutine; a value that cannot be printed
// reads as the constant below, which repeats nothing of it.
func PanicText(r interface{}) string {
	var text string
	printed := false
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = recover() }()
		text = Sprint(r)
		printed = true
	}()
	<-done
	if !printed {
		return "[panic value could not be printed]"
	}
	return text
}
