//go:build !race

package tsfixture

// raceEnabled reports whether the race detector is on (it slows replayed
// calls several times, so the per-call deadline is scaled).
const raceEnabled = false
