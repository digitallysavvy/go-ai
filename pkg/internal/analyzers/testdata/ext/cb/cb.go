// Package cb stands in for a third-party package that runs a function handed
// to it on a goroutine of its own (a host-function registry).
package cb

func Register(name string, f func()) { go f() }
