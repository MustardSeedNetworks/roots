// SPDX-License-Identifier: BUSL-1.1

package openapi

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
)

// TestErrorSchemaMatchesTheWire checks the schema against what apierr
// actually sends: every key of a fully populated Body, the keys an empty one
// still carries as required, and the closed code set as the enum.
func TestErrorSchemaMatchesTheWire(t *testing.T) {
	s := errorSchema()
	props := s["properties"].(map[string]any)

	full, err := json.Marshal(apierr.Body{
		Code: apierr.Internal, Message: "m", Hint: "h", Field: "f", RequestID: "r", RetryAfter: 1,
		Details: []apierr.Detail{{Field: "f", Reason: "r"}},
		Text:    &apierr.Text{Code: "c", Values: apierr.Values{"v": 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(full, &wire); err != nil {
		t.Fatal(err)
	}
	if got, want := slices.Sorted(maps.Keys(props)), slices.Sorted(maps.Keys(wire)); !slices.Equal(got, want) {
		t.Errorf("schema properties %v, wire keys %v", got, want)
	}

	empty, err := json.Marshal(apierr.Body{})
	if err != nil {
		t.Fatal(err)
	}
	var always map[string]any
	if err := json.Unmarshal(empty, &always); err != nil {
		t.Fatal(err)
	}
	var required []string
	for _, r := range s["required"].([]any) {
		required = append(required, r.(string))
	}
	if got, want := slices.Sorted(slices.Values(required)), slices.Sorted(maps.Keys(always)); !slices.Equal(got, want) {
		t.Errorf("required %v, keys an empty body still sends %v", got, want)
	}

	var enum []apierr.Code
	for _, c := range props["code"].(map[string]any)["enum"].([]any) {
		enum = append(enum, apierr.Code(c.(string)))
	}
	if !slices.Equal(enum, apierr.Codes()) {
		t.Errorf("code enum %v, want %v", enum, apierr.Codes())
	}

	detail := props["details"].(map[string]any)["items"].(map[string]any)
	if detail["type"] != "object" || !slices.Equal(detail["required"].([]any), []any{"reason"}) {
		t.Errorf("details item schema %v", detail)
	}
	for where, in := range map[string]any{"error": props["text"], "finding": detail["properties"].(map[string]any)["text"]} {
		text := in.(map[string]any)
		values := text["properties"].(map[string]any)["values"].(map[string]any)
		if text["type"] != "object" || !slices.Equal(text["required"].([]any), []any{"code"}) ||
			values["type"] != "object" || values["additionalProperties"] == nil || text["description"] == nil {
			t.Errorf("text schema of the %s %v", where, text)
		}
	}
	if props["retryAfter"].(map[string]any)["type"] != "integer" {
		t.Errorf("retryAfter schema %v", props["retryAfter"])
	}
}

func TestFieldSchemaRefusesUnknownKinds(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("a bool field was described instead of failing the build")
		}
	}()
	objectSchema(reflect.TypeOf(struct {
		B bool `json:"b"`
	}{}))
}
