package ai_test

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

func TestR121JSONDoorDeathMapKeysAndOmitting(t *testing.T) {
	faultcell.RunAll(t, []faultcell.Cell{
		{Name: "jsonstr-Marshal-map-key-loop", Run: func(t *testing.T) {
			_, err := jsonstr.Marshal(map[string]any{"o": map[any]int{vSelf(): 1}})
			t.Logf("err=%v", err)
		}},
		{Name: "jsonstr-Omitting-map-key-loop", Run: func(t *testing.T) {
			_, err := jsonstr.StdMarshalOmittingUnsupported(map[string]any{"o": map[any]int{vSelf(): 1}, "f": func() {}})
			t.Logf("err=%v", err)
		}},
		{Name: "jsonstr-Omitting-ptrrecv-by-value", Run: func(t *testing.T) {
			_, err := jsonstr.StdMarshalOmittingUnsupported(map[string]any{"m": vPtrRecv{X: vSelf()}})
			t.Logf("err=%v", err)
		}},
	})
}
