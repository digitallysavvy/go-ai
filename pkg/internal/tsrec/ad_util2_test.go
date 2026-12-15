package tsrec

// deferred returns adapters that leave every call of the named TS units
// partial with the same reason: the units are driven by streams, spies,
// mocks, timers or other TS runtime objects, which the pure-function engine
// does not replay (the spy / mock / stream design job).
func deferred(why string, names ...string) map[string]PureFn {
	m := map[string]PureFn{}
	for _, n := range names {
		m[n] = func([]interface{}) (interface{}, error) { return nil, untranslatable("%s", why) }
	}
	return m
}

// addFile registers one TS test file.
func addFile(pkg, file string, spec PureSpec) {
	pureFiles = append(pureFiles, pureFile{Pkg: pkg, TestFile: file, Spec: spec})
}

// merge copies the adapters of b into a.
func mergeAdapters(a map[string]PureFn, b map[string]PureFn) map[string]PureFn {
	for k, v := range b {
		a[k] = v
	}
	return a
}
