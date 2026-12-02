package workflow

import (
	"strings"
	"testing"
)

type r114revdagInner struct{ L, R *r114revdagLevel }

// The children sit in an embedded UNEXPORTED struct: encoding/json writes the
// promoted fields, so the typed marshal repeats them.
type r114revdagLevel struct {
	r114revdagInner
	N int
}

func TestR114revdagTypedLadderBehindEmbeddedUnexportedStructFailsClosed(t *testing.T) {
	old := ajvMaxMarshaledValues
	ajvMaxMarshaledValues = 1 << 10
	defer func() { ajvMaxMarshaledValues = old }()
	l := &r114revdagLevel{N: 1}
	for i := 0; i < 16; i++ {
		l = &r114revdagLevel{r114revdagInner: r114revdagInner{L: l, R: l}}
	}
	got := collectActionableErrors(map[string]interface{}{"x": l}, map[string]interface{}{}, nil, "data")
	if len(got) == 0 || !strings.Contains(strings.Join(got, ","), "too large") {
		t.Fatalf("issues = %v, want the too-large issue", got)
	}
}

// A config object referenced from 1,000 places is accepted.
func TestR114revdagModestSharingIsAccepted(t *testing.T) {
	type cfg struct {
		A, B, C int
		Tags    []string
	}
	shared := &cfg{1, 2, 3, []string{"x", "y"}}
	items := make([]interface{}, 1000)
	for i := range items {
		items[i] = map[string]interface{}{"cfg": shared, "i": i}
	}
	if got := collectActionableErrors(items, map[string]interface{}{}, nil, "data"); len(got) != 0 {
		t.Fatalf("issues = %v", got)
	}
}
