package harnessutil

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// ValidateLifecycleStateObject validates adapter lifecycle `data` the way the
// TS adapters' zod `lifecycleStateSchema` does: the data must be an object
// whose fields have the types dst declares, and live bridge coordinates (a
// `bridge` object) must carry every key dst's bridge struct declares without
// omitempty (the adapters' `port`, `privateKey` and `lastSeenEventId` since
// TS c849d37dac, so legacy token-based state is rejected). Empty data and
// JSON null are accepted. Unknown keys are kept (loose objects), so dst only
// needs the known fields.
func ValidateLifecycleStateObject(data json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &probe); err != nil {
		return fmt.Errorf("lifecycle state data must be an object: %w", err)
	}
	if err := jsonstr.StdUnmarshal(trimmed, dst); err != nil {
		return fmt.Errorf("invalid lifecycle state data: %w", err)
	}
	// zod's `.optional()` accepts a missing key but rejects an explicit null,
	// so a declared field carrying null is a schema failure, not "unset".
	for _, key := range jsonFieldNames(dst) {
		if raw, ok := probe[key]; ok && string(bytes.TrimSpace(raw)) == "null" {
			return fmt.Errorf("invalid lifecycle state data: %s must not be null", key)
		}
	}
	if err := RejectNullRecordValues(probe, "sandboxCredentialEnvironment"); err != nil {
		return err
	}
	if raw, ok := probe["bridge"]; ok {
		var coords map[string]json.RawMessage
		if err := json.Unmarshal(raw, &coords); err != nil {
			return fmt.Errorf("invalid lifecycle state data: bridge must be an object: %w", err)
		}
		for _, key := range requiredBridgeKeys(dst) {
			if v, ok := coords[key]; !ok || string(bytes.TrimSpace(v)) == "null" {
				return fmt.Errorf("invalid lifecycle state data: bridge.%s is required", key)
			}
		}
		// Only sandboxId is declared by these adapters' bridge schemas; other
		// keys (ACP's stateDir has its own validator) are stripped by z.object.
		if v, ok := coords["sandboxId"]; ok && string(bytes.TrimSpace(v)) == "null" {
			return fmt.Errorf("invalid lifecycle state data: bridge.sandboxId must not be null")
		}
	}
	return nil
}

// RejectNullRecordValues mirrors zod `z.record(z.string(), z.string())`: a
// null value inside the record at probe[key] is a schema failure, while Go's
// map[string]string would silently decode it to "". Absent keys and non-object
// values are left to the caller's typed decode.
func RejectNullRecordValues(probe map[string]json.RawMessage, key string) error {
	raw, ok := probe[key]
	if !ok {
		return nil
	}
	var rec map[string]json.RawMessage
	if json.Unmarshal(raw, &rec) != nil {
		return nil
	}
	for k, v := range rec {
		if string(bytes.TrimSpace(v)) == "null" {
			return fmt.Errorf("invalid lifecycle state data: %s.%s must be a string", key, k)
		}
	}
	return nil
}

// requiredBridgeKeys lists the JSON keys without omitempty of the struct
// behind dst's `bridge` field (the adapter's bridge coordinates schema). A
// dst without one falls back to the coordinates every adapter requires.
func requiredBridgeKeys(dst any) []string {
	t := reflect.TypeOf(dst)
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t != nil && t.Kind() == reflect.Struct {
		for i := 0; i < t.NumField(); i++ {
			name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
			if name != "bridge" {
				continue
			}
			bt := t.Field(i).Type
			for bt.Kind() == reflect.Pointer {
				bt = bt.Elem()
			}
			if bt.Kind() != reflect.Struct {
				break
			}
			var keys []string
			for j := 0; j < bt.NumField(); j++ {
				name, opts, _ := strings.Cut(bt.Field(j).Tag.Get("json"), ",")
				if name == "" || name == "-" || strings.Contains(","+opts+",", ",omitempty,") {
					continue
				}
				keys = append(keys, name)
			}
			return keys
		}
	}
	return []string{"port", "privateKey", "lastSeenEventId"}
}

// jsonFieldNames lists the JSON keys of the struct dst points to.
func jsonFieldNames(dst any) []string {
	t := reflect.TypeOf(dst)
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil || t.Kind() != reflect.Struct {
		return nil
	}
	var names []string
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			names = append(names, name)
		}
	}
	return names
}
