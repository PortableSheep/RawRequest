package templating

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

var bracketIndex = regexp.MustCompile(`\[(\d+)\]`)

// LookupResponse resolves "<request>.response.<status|headers.X|body[.path]>"
// against earlier responses. <request> is a request name or its position in
// the run ("request1"). ok is false when anything along the way is missing,
// so callers can report the reference instead of sending an empty value.
func LookupResponse(expr string, store map[string]map[string]interface{}) (string, bool) {
	name, rest, found := strings.Cut(expr, ".response.")
	resp := store[name]
	if !found || resp == nil {
		return "", false
	}
	field, path, _ := strings.Cut(rest, ".")
	if i := strings.IndexByte(field, '['); i >= 0 { // body[0].id
		field, path = rest[:i], rest[i:]
	}
	switch field {
	case "status":
		status, ok := resp["status"].(int)
		return strconv.Itoa(status), ok && path == ""
	case "headers":
		headers, _ := resp["headers"].(map[string]string)
		for k, v := range headers {
			if strings.EqualFold(k, path) {
				return v, true
			}
		}
	case "body", "json":
		body, _ := resp["body"].(string)
		if path == "" {
			return body, field == "body" || json.Valid([]byte(body))
		}
		return JSONPath(body, path)
	}
	return "", false
}

// JSONPath reads a dotted path such as "items.0.id" or "$.items[0].id".
// Strings are returned bare; other values as JSON.
func JSONPath(body, path string) (string, bool) {
	dec := json.NewDecoder(strings.NewReader(body))
	dec.UseNumber()
	var value interface{}
	if dec.Decode(&value) != nil {
		return "", false
	}
	path = bracketIndex.ReplaceAllString(strings.TrimPrefix(path, "$"), ".$1")
	for _, part := range strings.Split(strings.Trim(path, "."), ".") {
		switch node := value.(type) {
		case map[string]interface{}:
			next, ok := node[part]
			if !ok {
				return "", false
			}
			value = next
		case []interface{}:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(node) {
				return "", false
			}
			value = node[i]
		default:
			return "", false
		}
	}
	switch v := value.(type) {
	case string:
		return v, true
	case json.Number:
		return v.String(), true
	}
	data, err := json.Marshal(value)
	return string(data), err == nil
}

// Replace calls lookup for each {{expression}} and substitutes the result.
// Expressions it does not know stay as written.
func Replace(input string, lookup func(expr string) (string, bool)) string {
	if !strings.Contains(input, "{{") {
		return input
	}
	return unresolvedPattern.ReplaceAllStringFunc(input, func(match string) string {
		if v, ok := lookup(strings.TrimSpace(match[2 : len(match)-2])); ok {
			return v
		}
		return match
	})
}
