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
//     (Scope): status covered, covered-by-fixture, not-applicable or missing; the
//     how column says which rule filled the row, verified-by-read marks rows
//     checked by hand (build keeps them); xpkg is the reason for a reference
//     outside the package's Go directories.
//   - missing_allow.tsv and ceilings.go: the cases that are missing today. They
//     only shrink.
//
// TestTSMapIsComplete fails when:
//
//   - a TS case has no row, or a row has no case;
//   - a covered row names a Go test or t.Run literal that does not exist, whose
//     body is empty or starts with an unconditional skip or return, whose file a
//     default Linux run does not build (build constraint or _windows / _darwin
//     suffix), or that lies outside the Go directories of the row's TS package
//     (Scope in scope.go). A reference outside them needs a reason in the xpkg
//     column and the test must carry a "// TS:" comment for the case;
//   - a covered-by-fixture row names a recording or case file that does not
//     hold the case, a loader that does not load the file, or a case the replay
//     drops or skips: the case is in the suite's Skip list or the loader's skip
//     map, is dropped by tsfixture.Run / RunFn, its model is skipped by the
//     suite's SkipModel, or the suite compares only the request of a language
//     test (no LanguageResults) or the test is in SkipResults. Such a case is
//     missing, not covered;
//   - a not-applicable row's reason is not "<code>[:<arg>] <text>" with a code of
//     ReasonCodes (js-runtime, type-level, ts-only-api, framework-ui,
//     no-go-counterpart:<repo path>, documented-difference:<docs anchor>), an
//     anchor or path that does not resolve, or text under 20 characters;
//   - a missing row is not in missing_allow.tsv, an allow row is no longer
//     missing, or a TS package has more missing rows than its ceiling in
//     ceilings.go (the number only goes down: raising it is a change of Go
//     source). With TSMAP_BASE_REF set to the merge base the allow list may not
//     hold a key the base does not.
//
// TestSnapshotMatchesPin ties ts_cases.tsv.gz to the hash and case count in
// snapshot_pin.go. What CI can and cannot prove without the TS repository: it
// proves the snapshot is the one a reviewer saw in the diff that set the pin
// (editing the snapshot and its own header does not pass, because the pin is
// Go source the generator never writes) and that every row agrees with it. It
// does not prove the snapshot equals the TS tree at PinnedCommit: that needs a
// run with TSMAP_TS_REPO set to a TS checkout, which re-runs the extractor.
//
// How a Go test is found for a case (Build, first rule that matches):
//
//  1. cite: a "// TS: <ts test file> :: <describe chain> > <title>" comment line
//     directly above a Go test function or above a t.Run call (the TS path may
//     omit the packages/ prefix; the chain and title are exactly the chain_title
//     column of the map, with " #2" for a repeated title). Several lines may sit
//     above one test. This is the format to use when porting a case.
//  2. fixture: a TS-wire recording or testdata/tscases entry that the Go replay
//     really runs (see above).
//  3. oldmap: a Go test named by the old coverage report that contains the whole
//     title or at least 75% of its words.
//  4. cite (name): the Go file names the TS test file, a t.Run literal or table
//     name equals the title, and the title is unique in the TS file; title: the
//     same without the file name, for a title of 24+ characters unique in the
//     TS package; sim: a name with token Jaccard >= 0.80 and the same negation.
//
// A comment that merely contains the title is not a rule (measured precision
// 88 to 92%). Rules are measured against an independent hand-read sample
// (tsmapgen eval <sample.tsv>); a rule under 95% does not count as coverage.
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
