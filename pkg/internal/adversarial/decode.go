package adversarial

// Decode maps fuzz bytes to a value. The first byte picks the mode: even
// selects the base kind numbered by the second byte (light kinds only, modulo
// their count), odd builds a random tree from the remaining bytes. Empty input
// gives nil. Equal bytes give equal shapes.
func Decode(data []byte) any {
	if len(data) == 0 {
		return nil
	}
	if data[0]%2 == 0 {
		ks := lightBase()
		idx := 0
		if len(data) > 1 {
			idx = int(data[1])
		}
		return ks[idx%len(ks)].Build()
	}
	b := &builder{c: &byteChooser{b: data[1:]}, budget: maxBudget}
	return b.value(0)
}

// lightBase returns the base kinds Decode and Seed index (not heavy).
func lightBase() []Kind {
	var out []Kind
	for _, k := range baseKinds {
		if !k.Heavy {
			out = append(out, k)
		}
	}
	return out
}

// Seed returns the bytes Decode turns into the named base kind (a fuzz seed).
// It returns nil for an unknown or heavy kind. The index is a byte, so the
// light base list is limited to 256 kinds (checked by a test).
func Seed(name string) []byte {
	for i, k := range lightBase() {
		if k.Name == name {
			return []byte{0, byte(i)}
		}
	}
	return nil
}

// Seeds returns Seed for every light base kind, in list order.
func Seeds() [][]byte {
	var out [][]byte
	for _, k := range lightBase() {
		out = append(out, Seed(k.Name))
	}
	return out
}
