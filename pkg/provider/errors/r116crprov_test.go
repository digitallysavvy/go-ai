package errors

import "testing"

func TestR116crprovDownloadErrorTypedNilUnwrap(t *testing.T) {
	var e *DownloadError
	if e.Unwrap() != nil {
		t.Fatal("a typed-nil receiver has no cause")
	}
}
