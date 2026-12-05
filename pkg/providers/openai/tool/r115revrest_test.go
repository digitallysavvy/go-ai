package tool

import "testing"

type r115revrestBoom struct{}

func (r115revrestBoom) MarshalJSON() ([]byte, error) { panic("r115 marshal boom") }

// A tool config whose interface member panics while encoded gives no args
// (the existing unencodable behaviour), not a crash.
func TestR115revrestProviderArgsMarshalPanic(t *testing.T) {
	type cfg struct {
		Container interface{} `json:"container,omitempty"`
	}
	if got := providerArgs(cfg{Container: r115revrestBoom{}}); len(got) != 0 {
		t.Fatalf("args = %v", got)
	}
}
