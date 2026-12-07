// Package adversarial is the shared harness for tests that feed hostile
// caller-built values (cycles, pointers, typed nils, marshalers, schema
// wrappers, huge or deep values) to code that walks, copies, filters,
// sanitizes or serializes them.
//
// A fatal stack overflow cannot be recovered in Go, so a harness has to run the
// code under test in a child process and say which input killed it. This
// package supplies the four pieces every such test needs:
//
//   - Kinds: AllKinds lists named hostile values (Kind). Each Kind builds a
//     fresh value on every call, says whether it is cyclic, and carries the
//     verdict encoding/json gives for it (Oracle). Group names let an entry
//     pick the kinds that make sense for it. The base list is append-only:
//     Decode and Seed depend on its order. Kinds that need other packages
//     (schema wrappers) live in the schemakinds subpackage and are added with
//     RegisterKinds; a package that cannot import it (pkg/schema itself, which
//     would be an import cycle) registers its own wrappers the same way.
//   - Generation: NewGen(seed).Next() returns reproducible random values
//     (trees of maps, slices, *Node, marshalers, shared pointers and back
//     edges); Decode([]byte) maps fuzz bytes to a value with the same builder,
//     so testing.F targets and seeded loops hit the same shapes. Seed(name)
//     returns the bytes that Decode turns into one named base kind, for a
//     fuzz seed corpus. Decode never returns a heavy kind.
//   - Registry: Register(Entry) lists a function under a unique name
//     "<package path under pkg/>.<function>" (a string literal, so a lint can
//     find it by parsing). An Entry takes one value and returns a result and
//     an error, plus the policy for cyclic input (CycleError means the call
//     must return an error) and a Skip table for known defects (kind name to
//     reason).
//   - Runner: Matrix(t, opts) runs every registered entry over its kinds in a
//     child process (the same test binary, re-executed). The child prints a
//     marker before each kind, so a crash (stack overflow, timeout, exit) is
//     attributed to the entry and kind that caused it, and the run continues
//     with the remaining kinds in a fresh child. Run does the same for one
//     entry and returns a Report. Outcomes carry the error text and a bounded
//     rendering of the result; Report.Canonical gives stable bytes for golden
//     files.
//
// # Using it from a package test
//
//	func init() {
//	    adversarial.Register(adversarial.Entry{
//	        Name:    "schema.ApplyDefaults", // string literal
//	        Groups:  []string{adversarial.GroupMap, adversarial.GroupSlice},
//	        OnCycle: adversarial.CycleTerminates,
//	        Call: func(v any) (any, error) { return schema.ApplyDefaults(v, s), nil },
//	    })
//	}
//	func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) } // required, exact name
//	func TestAdversarialKinds(t *testing.T) { adversarial.Matrix(t, adversarial.RunOptions{}) }
//
// For a fuzz target: f.Add(adversarial.Seed("cyclic-map")) and
// f.Fuzz(adversarial.FuzzBody(entry)). Without a crash, FuzzBody still fails
// when a cyclic value is accepted by an entry with CycleError.
//
// Contract: a value from this package is never mutated by the harness, and a
// Kind's Build returns a new value every call, so entries may mutate theirs.
// Heavy kinds (5 MB []byte, 100k floats) run only for entries with
// IncludeHeavy. A walker that reads an unexported embedded struct sees
// read-only values (CanInterface is false); that is a property of reflect,
// not of the kind.
//
// # The budget model (round 116)
//
// The shared-value budget (pkg/internal/cycleguard: Budget, CountJSON) is
// checked as a model, not by hand-picked shapes. recipe.go and recipe_kinds.go
// define recipes (a tree of nodes of a fixed alphabet, plus REFs to earlier
// nodes) and build two values from one: Shared (a REF is aliasing) and
// Unshared (a REF is rebuilt, nothing aliases). recipe_spec.go is the spec, pure
// functions of the recipe: Units, SharedUnits, HasRef, MustAccept, MustReject,
// with the Weights of each class of entry point. recipe_gen.go enumerates every
// small recipe, draws random ones and builds the P5 ladders. budget_model.go
// runs the properties P0 to P6 of an entry point (BudgetAdapter) at small
// injected limits (cycleguard.SetWorkLimitForTest); budget_slots.go finds the
// positions of an input struct that can hold a container, by reflection. A
// lint in pkg/internal/registrylint fails for a budgeted walker without an
// adapter. The packages' r116budgetmodel_test.go files hold the adapters.
package adversarial
