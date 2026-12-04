package r117evade

import (
	cg "github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// 1 aliased import
func Aliased(v any) bool {
	b := cg.NewBudget(cg.WorkLimit)
	b.Work(1)
	return b.Exceeded()
}

// 2 package level closure
var PkgVar = func(v any) bool {
	b := cg.NewBudget(cg.WorkLimit)
	b.Work(1)
	return b.Exceeded()
}

// 3 generic
func Gen[T any](v T) bool {
	b := cg.NewBudget(cg.WorkLimit)
	b.Work(1)
	return b.Exceeded()
}

type W[T any] struct{ b *cg.Budget }

// 4 generic receiver
func (w *W[T]) Walk(v T) bool {
	w.b.Enter(v)
	w.b.Work(1)
	return w.b.Exceeded()
}

// 5 method value / func var in struct literal
var Tbl = map[string]func(any) bool{
	"x": func(v any) bool {
		b := cg.NewBudget(cg.WorkLimit)
		return b.Exceeded()
	},
}

// 6 Copies-only memo
func CloneIt(v []any) []any {
	p := cg.New()
	c := p.Copies()
	out, ok := cg.CopyOf(c, v)
	if ok {
		return out
	}
	return nil
}
