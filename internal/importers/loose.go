package importers

import (
	"encoding/json"
	"fmt"
	"strconv"

	"gopkg.in/yaml.v3"
)

// object reads decoded JSON or YAML whose shape varies between versions of
// the exporting app. Missing or unexpected fields read as empty.
type object map[string]any

func decode(data []byte) (object, error) {
	var root any
	if err := yaml.Unmarshal(data, &root); err != nil { // YAML is a superset of JSON
		return nil, err
	}
	m, ok := asObject(root)
	if !ok {
		return nil, fmt.Errorf("expected an object at the top level")
	}
	return m, nil
}

func asObject(v any) (object, bool) {
	switch m := v.(type) {
	case object:
		return m, true
	case map[string]any:
		return m, true
	case map[any]any: // YAML with non-string keys, such as status codes
		out := object{}
		for k, item := range m {
			out[fmt.Sprint(k)] = item
		}
		return out, true
	}
	return nil, false
}

func (o object) obj(key string) object {
	m, _ := asObject(o[key])
	return m
}

func (o object) list(key string) []any {
	l, _ := o[key].([]any)
	return l
}

func (o object) objects(key string) []object {
	var out []object
	for _, item := range o.list(key) {
		if m, ok := asObject(item); ok {
			out = append(out, m)
		}
	}
	return out
}

// str returns the first of the named fields that has a value.
func (o object) str(keys ...string) string {
	for _, key := range keys {
		if s := text(o[key]); s != "" {
			return s
		}
	}
	return ""
}

func (o object) flag(key string) bool {
	b, _ := o[key].(bool)
	return b
}

// text formats a scalar as written; objects and lists become JSON.
func text(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool, int, int64, uint64:
		return fmt.Sprint(t)
	}
	data, err := json.MarshalIndent(jsonSafe(v), "", "  ")
	if err != nil {
		return ""
	}
	return string(data)
}

func jsonSafe(v any) any {
	if m, ok := asObject(v); ok {
		out := map[string]any{}
		for k, item := range m {
			out[k] = jsonSafe(item)
		}
		return out
	}
	if list, ok := v.([]any); ok {
		out := make([]any, len(list))
		for i, item := range list {
			out[i] = jsonSafe(item)
		}
		return out
	}
	return v
}
