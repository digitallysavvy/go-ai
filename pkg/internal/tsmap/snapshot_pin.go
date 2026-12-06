package tsmap

// SnapshotSHA256 is the sha256 of the bytes of ts_cases.tsv.gz, and
// SnapshotCases its number of cases. They are written here by hand, after
// `tsmapgen extract` prints them, so that a change of the snapshot is a change
// of Go source in the same diff. Neither the generator nor the snapshot header
// rewrites them: a snapshot edited together with its own header hash fails
// TestSnapshotMatchesPin.
//
// What this proves without the TS repository: the snapshot is the one a
// reviewer saw in the diff that set these constants. It does not prove the
// snapshot equals the TS tree at PinnedCommit; only a run with TSMAP_TS_REPO
// set (see doc.go) does that.
const (
	SnapshotSHA256 = "3b6a8698d0a4256e3608d98f4f88cc00098911db1445c7e96737f0ff37635ff5"
	SnapshotCases  = 19360
)
