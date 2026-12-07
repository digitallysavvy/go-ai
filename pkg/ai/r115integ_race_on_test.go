//go:build race

package ai

// r115integAllocFactor scales the allocation bounds of memory tests: the
// race detector's instrumented build allocates up to twice what the normal
// build does for the same canonical write (measured: 237 -> 301 MB for a
// rejected ladder, 1041 -> 2069 MB for a rejected 4 KiB string ladder).
const r115integAllocFactor = 2
