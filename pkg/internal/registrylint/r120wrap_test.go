package registrylint

// Round 120: the wrap kind of the typed caller-code scans (r118callersweep,
// r119harnesstyped). Class: an SDK goroutine reaches caller code INDIRECTLY,
// through a type from outside this module that wraps a caller-supplied
// interface value. The deepgram close frame (RED-1) was written through
// *x/net/websocket.Conn.Close, which writes through the connection a
// DialOptions.WrapConn hook returned; the scans saw an ordinary concrete method
// and no hit. A call of a method of such a type is now a hit of kind "wrap".
//
// A type "wraps" when it is a named non-interface type declared outside the
// module, whose struct (looked at through pointers and nested structs, two
// levels deep) has a field of interface type (net.Conn, io.Reader, io.Writer,
// http.RoundTripper, error, ...), and the method is one that moves bytes or
// prints: Close, Read, Write, ReadFrom, WriteTo, Flush, Set*Deadline, Error,
// String, Unwrap, RoundTrip, Send, Receive. Codec.Send / Codec.Receive of x/net
// websocket (Message.Send(conn, v) writes through the conn) are named, because
// the Codec struct itself holds only funcs.
//
// Expect false positives (a bufio.Writer over an SDK buffer, an *url.Error the
// SDK made): each gets its own row with the reason read from the code.

import (
	"go/types"
	"strings"
)

var r120WrapMethods = map[string]bool{
	"Close": true, "Read": true, "Write": true, "ReadFrom": true, "WriteTo": true, "Flush": true,
	"SetDeadline": true, "SetReadDeadline": true, "SetWriteDeadline": true,
	"Error": true, "String": true, "Unwrap": true, "RoundTrip": true, "Send": true, "Receive": true,
	"WriteString": true, "WriteByte": true, "WriteRune": true,
}

var r120WrapNamed = map[string]bool{
	"(golang.org/x/net/websocket.Codec).Send":    true,
	"(golang.org/x/net/websocket.Codec).Receive": true,
}

// r120WrapDetail returns a non-empty detail when fn, called on recv, is a
// method of a wrapping type from outside the module.
func r120WrapDetail(fn *types.Func, recv types.Type) string {
	if fn.Pkg() == nil || strings.HasPrefix(fn.Pkg().Path(), "github.com/digitallysavvy/go-ai/") {
		return ""
	}
	if r120WrapNamed[fn.FullName()] {
		return "writes / reads through the connection of the caller-reachable conn"
	}
	if !r120WrapMethods[fn.Name()] {
		return ""
	}
	t := recv
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	named, ok := t.(*types.Named)
	if !ok || named.Obj().Pkg() == nil || strings.HasPrefix(named.Obj().Pkg().Path(), "github.com/digitallysavvy/go-ai/") {
		return ""
	}
	if _, isIface := named.Underlying().(*types.Interface); isIface {
		return ""
	}
	if !r120Wraps(named.Underlying(), 2, map[types.Type]bool{}) {
		return ""
	}
	return named.Obj().Pkg().Path() + "." + named.Obj().Name() + "." + fn.Name() + ": type wraps an interface value"
}

func r120Wraps(t types.Type, depth int, seen map[types.Type]bool) bool {
	if seen[t] {
		return false
	}
	seen[t] = true
	st, ok := t.Underlying().(*types.Struct)
	if !ok {
		return false
	}
	for i := 0; i < st.NumFields(); i++ {
		ft := st.Field(i).Type()
		if p, ok := ft.(*types.Pointer); ok {
			ft = p.Elem()
		}
		if _, ok := ft.Underlying().(*types.Interface); ok {
			return true
		}
		if depth > 0 && r120Wraps(ft, depth-1, seen) {
			return true
		}
	}
	return false
}
