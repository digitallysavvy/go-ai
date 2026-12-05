//go:build !race

package workflow

// r110wfvRace is set in a -race test binary (the matrix defers its heaviest kinds).
const r110wfvRace = false
