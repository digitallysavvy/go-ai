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
//   - missing_allow.tsv: the cases that are missing today (it only shrinks);
//     replay_census.tsv and verified_rows.tsv: hand and run tables.
//
// TestTSMapIsComplete fails when:
//
//   - a TS case has no row, or a row has no case;
//   - a covered row names a Go test or t.Run literal that does not exist, or
//     fails the CONTENT RULE (ContentProblem): the file is built by a default
//     Linux run (no build constraint, no _windows / _darwin suffix); the test, a
//     same-file helper it calls directly, and the enclosing test of a cited
//     t.Run contain no Skip / SkipNow / Skipf call anywhere, except one guarded
//     only by runtime.GOOS / runtime.GOARCH / testing.Short() (those rows have
//     status covered-conditional, counted and printed separately); and the
//     test (and the cited t.Run body) contains a call that can fail it:
//     t.Error*, t.Fatal*, t.Fail*, or a call that passes t on, reached before
//     any top-level return (a test that returns first is not a check). A reference
//     outside the Go directories of the row's TS package (Scope) needs a reason
//     in the xpkg column and a "// TS:" comment on that test. A cite row must
//     still find its "// TS:" comment on the test it names;
//   - a "// TS:" comment attaches to nothing (a blank line after it, a floating
//     comment: file:line is printed), matches no TS case (the nearest TS titles
//     of that file are printed: the directive must carry the TS title VERBATIM,
//     placeholders such as %s and $name included, not the expanded text of a
//     table row), or a second directive names the same case;
//   - a covered-by-fixture row names a recording or case file that does not
//     hold the case; a replay driver or loader that is not built by a default
//     run or cannot fail; a driver other than the test that replays the
//     recording (fal and azure have their own); a loader that is not the test
//     that replays the file; a loader that does not load the file; a tscases case
//     none of whose expectations the runner evaluates (a snapshot of an
//     expression it does not read, with path snapshots off); or a case the
//     replay does not run: in the suite's Skip list or
//     the loader's skip map, dropped by tsfixture.Run / RunFn, its model skipped
//     by SkipModel, request-only (no LanguageResults, or SkipResults), or listed
//     in replay_census.tsv (cases a default run skips, written by
//     `tsmapgen replay-census`, which RUNS the replays; its "#count" header lines
//     record the number of run-skipped cases per suite, and the checker fails when
//     the file holds fewer, so deleting a row fails). Fixture rows of
//     lazy-schemas.test.ts and census rows of kind unobservable are not fixture
//     rows: the replay cannot see what they assert;
//   - a not-applicable row is not from the two committed tables: na_paths.tsv (TS
//     path glob, reason code, the docs anchor or Go file that documents the area
//   - the checker only verifies it exists - base names excepted, reason) or
//     na_cases.tsv (case key, reason code, one-sentence reason), or its reason
//     differs from its table row. Whether a case really is not applicable is NOT
//     checked: it is established by hand samples (measured: bridge path rule
//     20/20 and 54/54 applicable, old-report rows 18/20 and 101/106). A reason of
//     the form "covered by X unit tests" is a coverage claim: the row is missing
//     until a directive exists;
//   - the append-only tables are violated: every settled row (covered,
//     covered-conditional, fixture, not-applicable) must be in
//     pkg/internal/registrylint/tsmap_ledger.tsv and every ledger key must still
//     be settled; every in-scope TS case must be in tsmap_known_cases.tsv and
//     every known case must still be in the snapshot. Both live under
//     pkg/internal/registrylint/, which `cichecks appendonly` protects against
//     the merge base on pull requests: removing or changing a row needs a commit
//     saying Spec-Change(<file>): <reason>. So in a default pull-request CI a
//     covered case cannot go back to missing, and a case cannot vanish from the
//     snapshot, unseen. LIMITS: protection starts with the first pull request
//     AFTER the one that introduces the tables (its base has none, so that
//     pull request can edit them freely), and holds only if the cichecks
//     appendonly job is a REQUIRED check on pull requests; it does not run on a
//     direct push or a ci/* scratch branch. The infra owner should make it
//     required and set TSMAP_BASE_REF in it;
//   - a missing or error-not-compared row is not in missing_allow.tsv, or an
//     allow row is no longer missing. With TSMAP_BASE_REF set to the merge base
//     the allow list may not hold a key the base's list lacks (extra strength).
//
// error-not-compared is a replayed case that expects an error whose wording the
// replay does not compare; it counts as missing for the gate.
//
// TestSnapshotMatchesPin ties ts_cases.tsv.gz to the hash and case count in
// snapshot_pin.go (Go source the generator never writes).
//
// WHAT THE CHECKER DOES NOT PROVE. It proves the references are real, built,
// not skipped and able to fail. It does not prove that the assertions are the
// right ones, nor that a test asserts the TS case's behaviour: a test can pass
// the content rule and still assert something else. That is what the
// hand-read samples (tsmapgen eval <sample.tsv>) and the mutation job are for.
// It also does not prove, without the TS repository, that the snapshot equals
// the TS tree at PinnedCommit: only a run with TSMAP_TS_REPO set does. The
// ledger and known-cases tables protect the pull-request run, not a direct push.
// Run-time skips are modelled from source or listed in the census; a skip the
// census did not see (a new one) is only found when the census is regenerated.
//
// How a Go test is found for a case (Build, first rule that matches; a rule
// under 95% measured precision does not count as coverage):
//
//  1. cite: a "// TS: <ts test file> :: <describe chain> > <title>" comment line
//     directly above a Go test function, above a t.Run call, or above a table
//     row (a composite literal element) of a test function; a directive above a
//     row or above a t.Run whose name is not a string literal attaches to the
//     enclosing test function, and the content rule applies to that function (the TS path may
//     omit the packages/ prefix; the chain and title are exactly the chain_title
//     column of the map, with " #2" for a repeated title). Several lines may sit
//     above one test. This is the only prose-free way to port a case; a prose
//     comment ("mirrors TS foo.test.ts") does not count (tsmapgen prose lists
//     them).
//  2. verified: a row in verified_rows.tsv, with the Go test name, re-checked
//     like any other row.
//  3. fixture: a TS-wire recording or testdata/tscases entry that the Go replay
//     really runs (see above).
//  4. oldmap:named: a Go test named by the old coverage report that contains the
//     whole title or at least 75% of its words.
//  5. title: a t.Run literal or table name equal to a TS title of 24+ characters
//     that is unique in the TS package, compared NORMALISED (NormLoose: lower
//     case, punctuation and placeholders removed, a leading "should" dropped,
//     words lightly stemmed, so "should produce x" matches "produces x"). Exact
//     comparison would lose 36 rows (more than the 20 allowed), so it is kept.
//
// The similarity rule and the name-plus-file rule were removed (measured 83%
// and an unproven bias): a Go test that ports a case but is not found is a
// missing row until its owner adds the "// TS:" comment.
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
