package providerutils

import "testing"

// Ruling 55: a pointer to an array and a pointer to its first element share
// an address; the ancestor key carries the type, so the element pointer
// inside the array is not a false "[Circular]" (TS JSON.stringify with a
// seen set marks only a value that is its own ancestor).
func TestV060platform2StringifyArrayElementPointerIsNotCircular(t *testing.T) {
	var arr [2]interface{}
	arr[0] = 7
	arr[1] = &arr[0]
	got, err := StringifyWithBigIntAndCycles(&arr)
	if err != nil {
		t.Fatal(err)
	}
	if got != `[7,7]` {
		t.Fatalf("got %s, want [7,7]", got)
	}

	// the same for a slice of arrays and a slice of the first array's items
	rows := [][2]interface{}{{1, 2}}
	inner := rows[0][:]
	got, err = StringifyWithBigIntAndCycles(map[string]interface{}{"rows": rows, "inner": []interface{}{inner}})
	if err != nil {
		t.Fatal(err)
	}
	if got != `{"inner":[[1,2]],"rows":[[1,2]]}` {
		t.Fatalf("got %s", got)
	}

	// a real cycle is still cut
	var self [1]interface{}
	self[0] = &self
	if got, err = StringifyWithBigIntAndCycles(&self); err != nil || got != `["[Circular]"]` {
		t.Fatalf("got %s, %v; want the cycle cut", got, err)
	}
}
