package procleak

import (
	"os"
	"os/exec"
	"reflect"
	"testing"
)

// kill-audit-2 I-2: a caller cannot reach the *exec.Cmd or the os.Process of
// a contained command, so it cannot add a second reaper (exec.Cmd.Wait or
// os.Process.Wait) behind procgroup. No exported field or promoted method
// leads to either type.
func TestCmdExposesNoSecondReaper(t *testing.T) {
	typ := reflect.TypeOf(Cmd{})
	bad := map[reflect.Type]bool{reflect.TypeOf(&exec.Cmd{}): true, reflect.TypeOf(&os.Process{}): true, reflect.TypeOf(exec.Cmd{}): true}
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if (f.IsExported() || f.Anonymous) && bad[f.Type] {
			t.Errorf("field %s exposes %s", f.Name, f.Type)
		}
	}
	ptr := reflect.TypeOf(&Cmd{})
	for i := 0; i < ptr.NumMethod(); i++ {
		m := ptr.Method(i)
		for j := 0; j < m.Type.NumOut(); j++ {
			if bad[m.Type.Out(j)] {
				t.Errorf("method %s returns %s", m.Name, m.Type.Out(j))
			}
		}
	}
	if _, ok := ptr.MethodByName("Wait"); !ok {
		t.Fatal("Cmd.Wait missing")
	}
	if _, ok := ptr.MethodByName("Process"); ok {
		t.Fatal("Cmd has a Process method")
	}
}
