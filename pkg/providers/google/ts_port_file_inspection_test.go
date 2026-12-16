package google

import (
	"errors"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of the convertToGoogleInteractionsInput cases of
// google-file-inspection.test.ts; each asserts the whole input array, as the
// TS toEqual does.

// TS: packages/google/src/google-file-inspection.test.ts :: keeps multiple selections of the same workbook separate
func TestTSPortFileInspectionKeepsSameWorkbookSelectionsSeparate(t *testing.T) {
	const xlsx = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	var parts []types.ContentPart
	for _, sheet := range []int{1, 3} {
		parts = append(parts, types.FileContent{
			MediaType: xlsx,
			FileData:  types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"google": portprovgInspectionURI}},
			ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"processing": map[string]interface{}{
				"type": "static", "spreadsheetOptions": map[string]interface{}{"sheetIndex": sheet},
			}}},
		})
	}
	steps, warnings, err := portprovgConvertInteractions(t, []types.Message{{Role: types.RoleUser, Content: parts}}, GoogleInteractionsProviderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rtWantEqual(t, steps, `[{"type":"user_input","content":[
	  {"type":"document","uri":"`+portprovgInspectionURI+`","mime_type":"`+xlsx+`","processing":{"type":"static","spreadsheet_options":{"sheet_index":1}}},
	  {"type":"document","uri":"`+portprovgInspectionURI+`","mime_type":"`+xlsx+`","processing":{"type":"static","spreadsheet_options":{"sheet_index":3}}}
	]}]`)
	_ = warnings
}

// TS: packages/google/src/google-file-inspection.test.ts :: uses per-file resolution before the call-level default
func TestTSPortFileInspectionPerFileResolutionBeforeCallDefault(t *testing.T) {
	steps, _, err := portprovgConvertInteractions(t, []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{
		MediaType: "application/pdf", FileData: types.FileData{Type: types.FileDataTypeData, DataString: "AQID"},
		ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"resolution": "high"}},
	}}}}, GoogleInteractionsProviderOptions{MediaResolution: "low"})
	if err != nil {
		t.Fatal(err)
	}
	rtWantEqual(t, steps, `[{"type":"user_input","content":[{"type":"document","data":"AQID","mime_type":"application/pdf","resolution":"high"}]}]`)
}

// TS: packages/google/src/google-file-inspection.test.ts :: rejects malformed inspection options before sending the whole file: %j
//
// The four TS option objects, each must throw (Go: a ValidationError; TS only
// asserts that something is thrown).
func TestTSPortFileInspectionRejectsMalformedOptions(t *testing.T) {
	for name, options := range map[string]map[string]interface{}{
		`{"resolution":"ultra_high"}`:                                              {"resolution": "ultra_high"},
		`{"processing":{"pageOptions":{"startPage":3}}}`:                           {"processing": map[string]interface{}{"pageOptions": map[string]interface{}{"startPage": 3}}},
		`{"processing":{"type":"static","spreadsheetOptions":[{"sheetIndex":1}]}}`: {"processing": map[string]interface{}{"type": "static", "spreadsheetOptions": []interface{}{map[string]interface{}{"sheetIndex": 1}}}},
		`{"processing":{"type":"static","pageOptions":{"startPage":0}}}`:           {"processing": map[string]interface{}{"type": "static", "pageOptions": map[string]interface{}{"startPage": 0}}},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := portprovgConvertInteractions(t, []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{
				MediaType: "application/pdf", FileData: types.FileData{Type: types.FileDataTypeData, DataString: "AQID"},
				ProviderOptions: map[string]interface{}{"google": options},
			}}}}, GoogleInteractionsProviderOptions{})
			var validation *providererrors.ValidationError
			if !errors.As(err, &validation) {
				t.Fatalf("err = %v (%T), want a thrown validation error", err, err)
			}
		})
	}
}
