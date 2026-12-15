//go:build !unix

package local

import "testing"

// No process groups here: the group-kill cells of this package are Unix only.
func r116hold(t *testing.T) (string, func(int)) { return "sleep 30", func(int) {} }
func r116running(t *testing.T, pid int) bool    { return false }
