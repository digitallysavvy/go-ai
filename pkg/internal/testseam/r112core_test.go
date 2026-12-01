package testseam

import (
	"net"
	"testing"
)

type r112coreConn struct{ net.Conn }

func TestR112coreDialConnHookSetAndRestore(t *testing.T) {
	if DialConnHook() != nil {
		t.Fatal("a hook is set before any test sets one")
	}
	var calls int
	restoreOuter := SetDialConnHook(func(c net.Conn) net.Conn { calls++; return c })
	restoreInner := SetDialConnHook(func(c net.Conn) net.Conn { return r112coreConn{c} })
	if _, ok := DialConnHook()(nil).(r112coreConn); !ok {
		t.Fatal("the inner hook is not the one in effect")
	}
	restoreInner()
	DialConnHook()(nil)
	if calls != 1 {
		t.Fatalf("outer hook not restored: %d calls", calls)
	}
	restoreOuter()
	if DialConnHook() != nil {
		t.Fatal("hook still set after restore")
	}
	SetDialConnHook(nil)()
}
