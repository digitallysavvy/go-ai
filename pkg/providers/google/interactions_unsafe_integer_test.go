package google

import (
	"strconv"
	"testing"
)

// TS pollingTimeoutMs is z.number().int().positive(): zod v4 .int() accepts
// only safe integers (|n| <= 2^53-1). A larger whole number, of any Go
// numeric type, is rejected instead of being converted to a huge (or, on
// some platforms, negative) int.
func TestInteractionsPollingTimeoutRejectsUnsafeIntegers(t *testing.T) {
	for _, v := range []interface{}{float64(1 << 60), float64(1 << 63), int64(1 << 60), uint64(1 << 63)} {
		if err := checkInteractionsOptionTypes(map[string]interface{}{"pollingTimeoutMs": v}); err == nil {
			t.Errorf("pollingTimeoutMs %T(%v) accepted", v, v)
		}
	}
	ok := []interface{}{float64(30000), 30000}
	if strconv.IntSize == 64 {
		ok = append(ok, float64(1<<53-1))
	}
	for _, v := range ok {
		if err := checkInteractionsOptionTypes(map[string]interface{}{"pollingTimeoutMs": v}); err != nil {
			t.Errorf("pollingTimeoutMs %T(%v): %v", v, v, err)
		}
	}
}
