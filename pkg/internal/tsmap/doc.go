// Package tsmap maps the test cases of the upstream TypeScript AI SDK to the
// Go tests that port them, and checks that no upstream case is forgotten.
//
// The extractor (extract.go) reads TypeScript test files as text, with no
// Node and no TypeScript parser: a lexer that knows comments, strings,
// template literals and regex literals, and a scanner that follows describe,
// it and test calls with their modifiers (skip, todo, each, skipIf ...). One
// case is a file, the chain of describe titles and the it / test title.
//
// Data, all committed next to this file:
//
//   - ts_cases.tsv.gz: every TS test case at the pinned commit (PinnedCommit),
//     with a body hash in its header.
//   - map/*.tsv: one row per case of a TS package that has a Go counterpart
//     (Scope): status covered, covered-by-fixture, not-applicable or missing.
//   - missing_allow.tsv: the cases that are missing today. It only shrinks.
//
// TestTSMapIsComplete fails when a TS case has no row, a row has no case, a
// covered row names a Go test or t.Run literal that does not exist, a
// not-applicable row has no reason, or a missing row is not in the allow
// list. Set TSMAP_TS_REPO to a TS checkout to re-run the extractor on the
// pinned commit instead of trusting the snapshot.
//
// Commands (run from the module root):
//
//	TSMAP_TS_REPO=<ai checkout> go run ./pkg/internal/tsmap/cmd/tsdiff <old> <new>
//	    TS cases added, removed, retitled or moved between two commits,
//	    grouped by Go directory: the work list of the next port.
//	TSMAP_TS_REPO=<ai checkout> go run ./pkg/internal/tsmap/cmd/tsmapgen extract|crosscheck|show
//	go run ./pkg/internal/tsmap/cmd/tsmapgen build [-old <coverage.md>]
//
// To move the pin: change PinnedCommit, run tsmapgen extract, then build; new
// cases appear as missing rows, which fail until covered or (for the
// release) added to the allow list by hand with the owner's agreement.
//
// To cover a case, add the Go test (naming the TS test file or the TS title
// in its comment or t.Run name, or a covered row with its reference), run
// tsmapgen build, and delete the case's row from missing_allow.tsv. Rows
// marked verified-by-read in the how column were checked by hand and are
// kept by build.
package tsmap
