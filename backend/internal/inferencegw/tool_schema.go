package inferencegw

import (
	"maps"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/packages/param"
)

// FixedOrderSchema returns s in a form that always encodes to the same bytes,
// which prompt caching needs. The SDK writes ExtraFields in random order but
// sorts the keys of a map, so a schema with extra fields becomes an override
// that holds one map. Its typed fields are then empty: read them with
// SchemaFields.
func FixedOrderSchema(s anthropic.ToolInputSchemaParam) anthropic.ToolInputSchemaParam {
	if len(s.ExtraFields) == 0 {
		return s
	}
	return param.Override[anthropic.ToolInputSchemaParam](SchemaFields(s))
}

// SchemaFields returns every field of s in a new map, whether or not s came
// from FixedOrderSchema.
func SchemaFields(s anthropic.ToolInputSchemaParam) map[string]any {
	fields := map[string]any{"type": "object"}
	if o, ok := s.Overrides(); ok {
		if m, ok := o.(map[string]any); ok {
			maps.Copy(fields, m)
		}
		return fields
	}
	maps.Copy(fields, s.ExtraFields)
	if s.Properties != nil {
		fields["properties"] = s.Properties
	}
	if s.Required != nil {
		fields["required"] = s.Required
	}
	return fields
}
