//go:build !race

package perfgate

// RaceEnabled reports whether the binary was built with the race detector.
const RaceEnabled = false
