//go:build race

package cycleguard

// r111gRace is set in a -race test binary, where json.Marshal of a deep cyclic
// value costs about 17 times more.
const r111gRace = true
