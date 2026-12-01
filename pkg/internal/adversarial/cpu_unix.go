//go:build unix

package adversarial

import (
	"syscall"
	"time"
)

// processCPU returns the user plus system CPU time this process has used so
// far. It does not advance while the process waits for a CPU on a starved
// runner, which is why the per-kind bound counts it instead of wall time.
func processCPU() (time.Duration, bool) {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0, false
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano()), true
}
