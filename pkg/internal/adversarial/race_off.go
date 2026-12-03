//go:build !race

package adversarial

// RaceEnabled is true in a -race binary (the model then runs a smaller sample).
const RaceEnabled = false
