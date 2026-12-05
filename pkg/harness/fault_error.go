package harness

import (
	"fmt"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// faultError is the error of a caller function whose guarded run ended in the
// fault f, in the wording of the harness (pkg/internal/guard's own text adds
// "without returning" to the Goexit form, which tests and docs quote without).
// what names the caller code. Callers test f != nil first.
func faultError(what string, f *guard.Fault) error {
	switch f.Kind {
	case guard.Goexit:
		return fmt.Errorf("%s ended its goroutine (runtime.Goexit)", what)
	case guard.Panic:
		return fmt.Errorf("%s panicked: %s", what, f.Text)
	}
	return f
}
