package cbcell

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// Round 119: shapes a callback can be held in, planted one struct each. Every
// struct below holds a caller's func in its exported field; the extended lint
// (LintIsExtended is true) must report each one. Files are named so that a
// declaration-order dependence shows (a.go uses a type declared in b.go).
func TestR119coreLintReportsEveryPlantedShape(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"a.go": `package s

type OrderLater struct{ F LaterFunc2 }
type LaterAlias2 = LaterFunc2
type ViaAlias struct{ F LaterAlias2 }
type TypeOfLocal struct{ F A2 }
type A2 B2
`,
		"b.go": `package s

type B2 func()
type LaterFunc2 func()

type Direct struct{ F func() }
type Ptr struct{ F *func() }
type PtrPtr struct{ F **func() }
type Slice struct{ F []func() }
type SliceOfSlice struct{ F [][]func() }
type Array struct{ F [2]func() }
type Map struct{ F map[string]func() }
type MapOfSlice struct{ F map[string][]func() }
type Chan struct{ F chan func() }
type Embedded struct{ B2 }
type EmbeddedPtr struct{ *B2 }
type AnonStruct struct{ F struct{ G func() } }
type Generic struct{ F Box[func()] }
type GenericTwo struct{ F Pair[int, func()] }
type Atomic struct{ F atomic.Pointer[func()] }
type ForeignOdd struct{ F other.Tokener }
type ViaPrivateStruct struct{ In inner }
type ViaPrivateSlice struct{ In []inner }
type ViaPrivatePtr struct{ In *inner }
type ViaExportedStructNotLinted struct{ In Plain }

type inner struct{ G func() }
type Plain struct{ N int }
type Box[T any] struct{ V T }
type Pair[A, B any] struct{}
`,
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	msgs := LintExtended(t, dir, Table{}, nil)
	reported := map[string]bool{}
	for _, m := range msgs {
		for _, n := range []string{"OrderLater", "ViaAlias", "TypeOfLocal", "Direct", "PtrPtr", "Ptr", "SliceOfSlice", "Slice", "Array", "MapOfSlice", "Map", "Chan", "EmbeddedPtr", "Embedded", "AnonStruct", "GenericTwo", "Generic", "Atomic", "ForeignOdd", "ViaPrivateStruct", "ViaPrivateSlice", "ViaPrivatePtr"} {
			if contains(m, "struct "+n+" ") {
				reported[n] = true
			}
		}
	}
	var missed []string
	for _, n := range []string{"OrderLater", "ViaAlias", "TypeOfLocal", "Direct", "Ptr", "PtrPtr", "Slice", "SliceOfSlice", "Array", "Map", "MapOfSlice", "Chan", "Embedded", "EmbeddedPtr", "AnonStruct", "Generic", "GenericTwo", "Atomic", "ViaPrivateStruct", "ViaPrivateSlice", "ViaPrivatePtr"} {
		if !reported[n] {
			missed = append(missed, n)
		}
	}
	sort.Strings(missed)
	if len(missed) > 0 {
		t.Errorf("the extended lint misses %d planted shapes: %v", len(missed), missed)
	}
	if reported["ForeignOdd"] {
		t.Log("ForeignOdd (a foreign func type not named like a callback) reported")
	}
}
