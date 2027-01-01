// Package schemacheck checks HTTP responses against an OpenAPI 3.0 or 3.1
// document: is the path documented, is the status documented, and does a JSON
// body fit the schema.
package schemacheck

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"rawrequest/internal/importers"
)

// resourceURL names the document inside the schema compiler. Schemas are
// compiled from JSON pointers into it, so "#/components/schemas/..."
// references resolve without any copying.
const resourceURL = "openapi:///document"

// Spec is a loaded OpenAPI document. It is safe for concurrent use.
type Spec struct {
	root   map[string]any
	routes []*route

	mu       sync.Mutex // guards compiler and schemas
	compiler *jsonschema.Compiler
	schemas  map[string]compiled
}

type compiled struct {
	schema *jsonschema.Schema
	err    error
}

// route is one path template of the document.
type route struct {
	template string
	item     map[string]any
	pointer  []string // where item is in the document
	literal  int      // characters outside {parameters}: more is more specific
	exact    []*regexp.Regexp
	loose    *regexp.Regexp // without a server's base path
}

// Load reads an OpenAPI 3.0 or 3.1 document in JSON or YAML. read is given
// path and returns the file's content; nil reads from disk. References must
// be local ("#/components/schemas/Pet"): a document that refers to other
// files or URLs is rejected.
func Load(path string, read func(string) ([]byte, error)) (*Spec, error) {
	if read == nil {
		read = os.ReadFile
	}
	data, err := read(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read the OpenAPI document %s: %w", path, err)
	}
	spec, err := parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return spec, nil
}

func parse(data []byte) (*Spec, error) {
	decoded, err := importers.DecodeDocument(data)
	if err != nil {
		return nil, fmt.Errorf("not valid JSON or YAML: %w", err)
	}
	root, _ := normalize(decoded).(map[string]any)
	version, _ := root["openapi"].(string)
	draft := jsonschema.Draft2020
	switch {
	case root["swagger"] != nil:
		return nil, errors.New("Swagger 2.0 documents are not supported; convert the document to OpenAPI 3 first")
	case root["openapi"] == nil:
		return nil, errors.New(`not an OpenAPI document: it has no "openapi" field`)
	case strings.HasPrefix(version, "3.0"):
		draft = jsonschema.Draft4 // the dialect 3.0 schemas are closest to
	case !strings.HasPrefix(version, "3."):
		return nil, fmt.Errorf("OpenAPI version %q is not supported; 3.0 and 3.1 are", fmt.Sprint(root["openapi"]))
	}
	paths, ok := root["paths"].(map[string]any)
	if root["paths"] != nil && !ok {
		return nil, errors.New(`"paths" must be an object`)
	}
	if len(paths) == 0 {
		return nil, errors.New("the document describes no paths")
	}
	if err := checkReferences(root, root, nil); err != nil {
		return nil, err
	}
	translateNullable(root)

	s := &Spec{root: root, schemas: map[string]compiled{}, compiler: jsonschema.NewCompiler()}
	s.compiler.DefaultDraft(draft)
	if err := s.compiler.AddResource(resourceURL, root); err != nil {
		return nil, err
	}
	rootBases := basePaths(root["servers"])
	templates := make([]string, 0, len(paths))
	for template := range paths {
		templates = append(templates, template)
	}
	sort.Strings(templates)
	for _, template := range templates {
		if !strings.HasPrefix(template, "/") {
			if strings.HasPrefix(template, "x-") {
				continue
			}
			return nil, fmt.Errorf("the path %q must start with a slash", template)
		}
		if _, ok := paths[template].(map[string]any); !ok {
			return nil, fmt.Errorf("the path %q must be an object", template)
		}
		item, pointer := s.resolve(paths[template], []string{"paths", template})
		bases := basePaths(item["servers"])
		for _, operation := range item {
			if op, ok := operation.(map[string]any); ok {
				bases = append(bases, basePaths(op["servers"])...)
			}
		}
		if len(bases) == 0 {
			bases = rootBases
		}
		if len(bases) == 0 {
			bases = []string{""}
		}
		pattern, literal := templatePattern(template)
		r := &route{template: template, item: item, pointer: pointer, literal: literal, loose: regexp.MustCompile("^" + pattern + "/?$")}
		for _, base := range bases {
			r.exact = append(r.exact, regexp.MustCompile("^"+base+pattern+"/?$"))
		}
		s.routes = append(s.routes, r)
	}
	return s, nil
}

// normalize gives decoded YAML the shape of decoded JSON: string keys, and
// no dates.
func normalize(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, item := range t {
			t[k] = normalize(item)
		}
		return t
	case map[any]any:
		out := make(map[string]any, len(t))
		for k, item := range t {
			out[fmt.Sprint(k)] = normalize(item)
		}
		return out
	case []any:
		for i, item := range t {
			t[i] = normalize(item)
		}
		return t
	case time.Time:
		return t.Format(time.RFC3339)
	}
	return v
}

// checkReferences rejects references that Validate could not follow.
func checkReferences(root map[string]any, v any, at []string) error {
	switch t := v.(type) {
	case map[string]any:
		if ref, ok := t["$ref"].(string); ok {
			if !strings.HasPrefix(ref, "#") {
				return fmt.Errorf("the reference %q at %s points outside the document, which is not supported; bundle the document into one file", ref, pointerText(at))
			}
			if _, found := lookup(root, ref); !found {
				return fmt.Errorf("the reference %q at %s points at nothing", ref, pointerText(at))
			}
		}
		for k, item := range t {
			if k == "example" || k == "examples" {
				continue // data, not schemas
			}
			if err := checkReferences(root, item, append(at[:len(at):len(at)], k)); err != nil {
				return err
			}
		}
	case []any:
		for i, item := range t {
			if err := checkReferences(root, item, append(at[:len(at):len(at)], fmt.Sprint(i))); err != nil {
				return err
			}
		}
	}
	return nil
}

// lookup follows a local reference such as "#/components/schemas/Pet".
func lookup(root map[string]any, ref string) (any, bool) {
	tokens, ok := referenceTokens(ref)
	if !ok {
		return nil, false
	}
	var current any = root
	for _, token := range tokens {
		switch t := current.(type) {
		case map[string]any:
			if current, ok = t[token]; !ok {
				return nil, false
			}
		case []any:
			index := -1
			if _, err := fmt.Sscanf(token, "%d", &index); err != nil || index < 0 || index >= len(t) {
				return nil, false
			}
			current = t[index]
		default:
			return nil, false
		}
	}
	return current, true
}

func referenceTokens(ref string) ([]string, bool) {
	if ref == "#" {
		return nil, true
	}
	pointer, ok := strings.CutPrefix(ref, "#/")
	if !ok {
		return nil, false
	}
	tokens := strings.Split(pointer, "/")
	for i, token := range tokens {
		tokens[i] = strings.NewReplacer("~1", "/", "~0", "~").Replace(token)
	}
	return tokens, true
}

func pointerText(tokens []string) string {
	var sb strings.Builder
	for _, token := range tokens {
		sb.WriteString("/" + strings.NewReplacer("~", "~0", "/", "~1").Replace(token))
	}
	if sb.Len() == 0 {
		return "the top level"
	}
	return sb.String()
}

// resolve follows the "$ref" of a path item or response, and returns where
// the result is in the document.
func (s *Spec) resolve(v any, at []string) (map[string]any, []string) {
	m, _ := v.(map[string]any)
	for hops := 0; hops < 20 && m != nil; hops++ {
		ref, ok := m["$ref"].(string)
		if !ok {
			break
		}
		target, _ := lookup(s.root, ref)
		m, _ = target.(map[string]any)
		at, _ = referenceTokens(ref)
	}
	return m, at
}

// translateNullable rewrites OpenAPI 3.0's "nullable: true" into JSON Schema.
// A schema with a type gets "null" as a second type (and in its enum);
// anything else, such as a reference, is wrapped in anyOf.
func translateNullable(v any) {
	switch t := v.(type) {
	case map[string]any:
		for _, item := range t {
			translateNullable(item)
		}
		if nullable, _ := t["nullable"].(bool); !nullable {
			return
		}
		delete(t, "nullable")
		if kind, ok := t["type"].(string); ok {
			t["type"] = []any{kind, "null"}
			if enum, ok := t["enum"].([]any); ok {
				t["enum"] = append(append([]any{}, enum...), nil)
			}
			return
		}
		if _, ok := t["type"].([]any); ok {
			return // 3.1 spelling; says itself whether null is allowed
		}
		inner := make(map[string]any, len(t))
		for k, item := range t {
			inner[k] = item
			delete(t, k)
		}
		t["anyOf"] = []any{map[string]any{"type": "null"}, inner}
	case []any:
		for _, item := range t {
			translateNullable(item)
		}
	}
}

var templateParameter = regexp.MustCompile(`\{[^/{}]*\}`)

// templatePattern turns "/pets/{petId}" into a regular expression, and counts
// the characters that must match literally.
func templatePattern(template string) (pattern string, literal int) {
	template = strings.TrimSuffix(template, "/")
	last := 0
	for _, at := range templateParameter.FindAllStringIndex(template, -1) {
		pattern += regexp.QuoteMeta(template[last:at[0]]) + `[^/]+`
		literal += at[0] - last
		last = at[1]
	}
	return pattern + regexp.QuoteMeta(template[last:]), literal + len(template) - last
}

// basePaths returns the path part of each server URL as a regular expression,
// so "https://api.example.com/v1" makes "/v1/pets" match the path "/pets".
func basePaths(servers any) []string {
	list, _ := servers.([]any)
	var bases []string
	for _, entry := range list {
		server, _ := entry.(map[string]any)
		address, ok := server["url"].(string)
		if !ok {
			continue
		}
		if cut := strings.IndexAny(address, "?#"); cut >= 0 {
			address = address[:cut]
		}
		if scheme := strings.Index(address, "://"); scheme >= 0 {
			address = address[scheme+3:]
			if slash := strings.Index(address, "/"); slash >= 0 {
				address = address[slash:]
			} else {
				address = ""
			}
		} else if !strings.HasPrefix(address, "/") {
			address = "/" + address
		}
		base, _ := templatePattern(address)
		bases = append(bases, base)
	}
	return bases
}

// schemaAt compiles the schema at a JSON pointer into the document, once.
func (s *Spec) schemaAt(pointer []string) (*jsonschema.Schema, error) {
	var sb strings.Builder
	sb.WriteString(resourceURL + "#")
	for _, token := range pointer {
		sb.WriteString("/" + fragmentEscape(strings.NewReplacer("~", "~0", "/", "~1").Replace(token)))
	}
	location := sb.String()
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.schemas[location]; ok {
		return c.schema, c.err
	}
	schema, err := s.compiler.Compile(location)
	s.schemas[location] = compiled{schema, err}
	return schema, err
}

// fragmentEscape percent-encodes what may not appear in a URL fragment.
func fragmentEscape(token string) string {
	var sb strings.Builder
	for i := 0; i < len(token); i++ {
		c := token[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~!$&'()*+,;=:@", c) >= 0 {
			sb.WriteByte(c)
		} else {
			fmt.Fprintf(&sb, "%%%02X", c)
		}
	}
	return sb.String()
}
