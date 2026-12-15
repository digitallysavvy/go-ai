package tsrec

// init builds one adapter table per bulk file: hand-written adapters first,
// then every other recorded unit is classified (see ad_zz_bulk_data_test.go).
func init() {
	for _, f := range bulkFiles {
		pkg, file := f[0], f[1]
		spec := PureSpec{Adapters: map[string]PureFn{}, NoGo: map[string]string{}, NeedsHook: map[string]string{}}
		man := manualAdapters[pkg+"|"+file]
		for k, v := range man {
			spec.Adapters[k] = v
		}
		for _, r := range bulkRows {
			if r.pkg != pkg || r.file != file || man[r.fn] != nil {
				continue
			}
			switch r.kind {
			case "nogo":
				spec.NoGo[r.fn] = r.text
			case "hook":
				spec.NeedsHook[r.fn] = r.text
			default:
				why := r.text
				spec.Adapters[r.fn] = func([]interface{}) (interface{}, error) { return nil, untranslatable("%s", why) }
			}
		}
		addFile(pkg, file, spec)
	}
}
