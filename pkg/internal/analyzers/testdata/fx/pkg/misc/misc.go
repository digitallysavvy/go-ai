// Package misc holds the recovercensus fixtures.
package misc

func Unlisted(f func()) (err error) {
	defer func() {
		if r := recover(); r != nil { // want recovercensus "not listed"
			err = nil
		}
	}()
	f()
	return nil
}

func Listed(f func()) {
	defer func() { _ = recover() }()
	f()
}

// a local function named recover is not the builtin.
func Shadow() {
	recover := func() any { return nil }
	_ = recover()
}
