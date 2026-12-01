package cycleguard

import (
	"os"
	"testing"
)

// r111gIterations is the case count of a seeded random differential test:
// full everywhere except under -race, where the generator's first
// `reduced` iterations run (same seed, same i%2 / i%3 shape pattern, so every
// kind of value is still drawn) unless GOAI_NIGHTLY=1 asks for the full count.
// Measured: TestR107cgCheckAgreesWithEncodingJSON took 74 s of the 304 s
// cycleguard cost of CI shard 3 under -race (4.4 s without it).
func r111gIterations(full, reduced int) int {
	if r111gRace && os.Getenv("GOAI_NIGHTLY") != "1" {
		return reduced
	}
	return full
}

func TestR111gIterationsReduceOnlyUnderRace(t *testing.T) {
	t.Setenv("GOAI_NIGHTLY", "")
	got := r111gIterations(24000, 4000)
	want := 24000
	if r111gRace {
		want = 4000
	}
	if got != want {
		t.Fatalf("iterations = %d, want %d (race=%v)", got, want, r111gRace)
	}
	t.Setenv("GOAI_NIGHTLY", "1")
	if got := r111gIterations(24000, 4000); got != 24000 {
		t.Fatalf("GOAI_NIGHTLY=1 gave %d iterations, want the full 24000", got)
	}
}
