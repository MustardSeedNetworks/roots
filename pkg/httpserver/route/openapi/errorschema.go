// SPDX-License-Identifier: BUSL-1.1

package openapi

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
)

// errorSchema is [apierr.Body], the body every failed request answers with
// (ADR-0006), as an OpenAPI schema object. It is reflected from the Go type,
// so the document cannot describe a field the daemon does not send, and the
// code is enumerated from the closed set. Generate publishes it as
// components.schemas.Error.
func errorSchema() map[string]any {
	s := objectSchema(reflect.TypeFor[apierr.Body]())
	props, _ := s["properties"].(map[string]any)
	code, _ := props["code"].(map[string]any)
	enum := make([]any, 0, len(apierr.Codes()))
	for _, c := range apierr.Codes() {
		enum = append(enum, string(c))
	}
	code["enum"] = enum
	text, _ := props["text"].(map[string]any)
	text["description"] = "Names the message for a client that words it itself: a code for the cause and the values " +
		"in the sentence. message and hint are always sent in English; show those for a code you do not know. " +
		"Values are not escaped."
	details, _ := props["details"].(map[string]any)
	detail, _ := details["items"].(map[string]any)
	detailProps, _ := detail["properties"].(map[string]any)
	reason, _ := detailProps["text"].(map[string]any)
	reason["description"] = "Names the reason as text names the message. A list that was cut ends with the code " +
		apierr.TextMoreFindings + " and the number count."
	return s
}

// objectSchema covers the kinds apierr.Body is built from. A field of any
// other kind panics: it means Body grew a field this schema would misdescribe,
// and the test that calls errorSchema fails before a release does.
func objectSchema(t reflect.Type) map[string]any {
	props := map[string]any{}
	var required []any
	for f := range t.Fields() {
		name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" || !f.IsExported() {
			continue
		}
		props[name] = fieldSchema(f.Type)
		if !strings.Contains(opts, "omitempty") {
			required = append(required, name)
		}
	}
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func fieldSchema(t reflect.Type) map[string]any {
	if t == reflect.TypeFor[apierr.Values]() {
		return map[string]any{"type": "object", "additionalProperties": map[string]any{
			"oneOf": []any{map[string]any{"type": "string"}, map[string]any{"type": "number"}},
		}}
	}
	switch t.Kind() {
	case reflect.Pointer:
		return fieldSchema(t.Elem())
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Int, reflect.Int32, reflect.Int64:
		return map[string]any{"type": "integer"}
	case reflect.Slice:
		return map[string]any{"type": "array", "items": fieldSchema(t.Elem())}
	case reflect.Struct:
		return objectSchema(t)
	}
	panic(fmt.Sprintf("openapi: apierr.Body has a %s field the error schema cannot describe", t.Kind()))
}
