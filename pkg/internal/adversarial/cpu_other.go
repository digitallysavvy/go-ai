//go:build !unix

package adversarial

import "time"

// processCPU is unavailable here; the per-kind bound falls back to wall time.
func processCPU() (time.Duration, bool) { return 0, false }
