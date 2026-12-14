package providerutils

import "github.com/digitallysavvy/go-ai/pkg/provider"

// NormalizeBatchRequestCounts mirrors TypeScript's
// normalizeBatchRequestCounts (packages/provider-utils/src/normalize-batch-request-counts.ts):
// returns nil unless every count is present (non-nil), a non-negative safe
// integer (at most 2^53 - 1, as Number.isSafeInteger), and
// pending+completed+failed equals total. The sum is taken in int64, which
// cannot wrap for three safe integers (and not on a 32-bit int either).
func NormalizeBatchRequestCounts(total, pending, completed, failed *int) *provider.BatchRequestCounts {
	if total == nil || pending == nil || completed == nil || failed == nil {
		return nil
	}
	for _, c := range []int{*total, *pending, *completed, *failed} {
		if c < 0 || int64(c) > maxSafeInteger {
			return nil
		}
	}
	if int64(*pending)+int64(*completed)+int64(*failed) != int64(*total) {
		return nil
	}
	return &provider.BatchRequestCounts{
		Total:     *total,
		Pending:   *pending,
		Completed: *completed,
		Failed:    *failed,
	}
}
