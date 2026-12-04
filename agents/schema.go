package agents

import (
	"reflect"
	"strings"
	"time"
)

// SchemaFor builds a JSON Schema for a Go type, for tool parameters and structured output.
//
// Struct fields use their json names. A field is required unless it is a pointer or its
// json tag has omitempty. Tags add detail:
//
//	type Args struct {
//		OrderID string   `json:"order_id" description:"The order number, like 1042."`
//		Include string   `json:"include,omitempty" enum:"items,all"`
//		Tags    []string `json:"tags,omitempty"`
//	}
func SchemaFor(v any) map[string]any {
	t := reflect.TypeOf(v)
	if t == nil {
		return emptyObject()
	}
	return schemaOf(t, map[reflect.Type]bool{})
}

func emptyObject() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}
}

var timeType = reflect.TypeOf(time.Time{})

func schemaOf(t reflect.Type, seen map[reflect.Type]bool) map[string]any {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == timeType {
		return map[string]any{"type": "string", "format": "date-time"}
	}
	switch t.Kind() {
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice, reflect.Array:
		return map[string]any{"type": "array", "items": schemaOf(t.Elem(), seen)}
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": schemaOf(t.Elem(), seen)}
	case reflect.Interface, reflect.Invalid, reflect.Uintptr, reflect.Complex64, reflect.Complex128,
		reflect.Chan, reflect.Func, reflect.Pointer, reflect.UnsafePointer:
		return map[string]any{}
	case reflect.Struct:
		if seen[t] {
			return map[string]any{"type": "object"}
		}
		seen[t] = true
		defer delete(seen, t)
		properties := map[string]any{}
		required := []string{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			tag := strings.SplitN(f.Tag.Get("json"), ",", 2)
			name, opts := tag[0], ""
			if len(tag) == 2 {
				opts = tag[1]
			}
			if name == "-" {
				continue
			}
			if f.Anonymous && name == "" && f.Type.Kind() == reflect.Struct {
				embedded := schemaOf(f.Type, seen)
				props, _ := embedded["properties"].(map[string]any) //nolint:errcheck // schemaOf always builds this map for structs
				for k, v := range props {
					properties[k] = v
				}
				if req, ok := embedded["required"].([]string); ok {
					required = append(required, req...)
				}
				continue
			}
			if name == "" {
				name = f.Name
			}
			prop := schemaOf(f.Type, seen)
			if d := f.Tag.Get("description"); d != "" {
				prop["description"] = d
			}
			if e := f.Tag.Get("enum"); e != "" {
				values := []any{}
				for _, v := range strings.Split(e, ",") {
					values = append(values, strings.TrimSpace(v))
				}
				prop["enum"] = values
			}
			properties[name] = prop
			if f.Type.Kind() != reflect.Pointer && !strings.Contains(opts, "omitempty") {
				required = append(required, name)
			}
		}
		out := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
		if len(required) > 0 {
			out["required"] = required
		}
		return out
	default:
		return map[string]any{}
	}
}
