package schemacheck

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"mime"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// What a Problem is about.
const (
	KindRequest     = "request"      // the request URL could not be read
	KindPath        = "path"         // the path is not in the document
	KindMethod      = "method"       // the path is, but not with this method
	KindStatus      = "status"       // the operation documents no such status
	KindContentType = "content-type" // a JSON body where none is documented
	KindBody        = "body"         // the body does not fit the schema
	KindSpec        = "spec"         // the document's schema cannot be used
)

// maxProblems caps the problems of one body; a wrong list repeats itself.
const maxProblems = 25

// Problem is one way a response differs from the document.
type Problem struct {
	Kind string `json:"kind"`
	// Path points into the response body like a JSON pointer: "/items/0/price".
	// It is empty for the body as a whole and for problems that are not about
	// the body.
	Path    string `json:"path"`
	Message string `json:"message"`
}

// String formats a problem for display: "/items/0/price: expected number, got
// string".
func (p Problem) String() string {
	switch {
	case p.Path != "":
		return p.Path + ": " + p.Message
	case p.Kind == KindBody:
		return "body: " + p.Message
	}
	return p.Message
}

// Validate checks one response. requestURL is the address that was requested;
// only its path is used, and the base path of the document's servers is
// taken off it. The status is looked up exactly, then as a range ("2XX"),
// then as "default". Only JSON bodies are checked against a schema: other
// content types pass. No problems means the response fits the document.
func (s *Spec) Validate(method, requestURL string, status int, contentType string, body []byte) []Problem {
	method = strings.ToUpper(strings.TrimSpace(method))
	paths, err := requestPaths(requestURL)
	if err != nil {
		return []Problem{{Kind: KindRequest, Message: fmt.Sprintf("cannot read the request URL %q: %v", requestURL, err)}}
	}
	r := s.match(paths)
	if r == nil {
		return []Problem{{Kind: KindPath, Message: fmt.Sprintf("%s %s is not in the OpenAPI document", method, paths[0])}}
	}
	operation, ok := r.item[strings.ToLower(method)].(map[string]any)
	if !ok {
		return []Problem{{Kind: KindMethod, Message: fmt.Sprintf("%s is not documented for %s (documented: %s)", method, r.template, documented(r.methods()))}}
	}
	at := append(r.pointer[:len(r.pointer):len(r.pointer)], strings.ToLower(method), "responses")
	responses, _ := operation["responses"].(map[string]any)
	code, found := pickResponse(responses, status)
	if !found {
		return []Problem{{Kind: KindStatus, Message: fmt.Sprintf("status %d is not documented for %s %s (documented: %s)", status, method, r.template, documented(statusKeys(responses)))}}
	}
	response, at := s.resolve(responses[code], append(at, code))
	content, _ := response["content"].(map[string]any)
	if len(content) == 0 || method == "HEAD" {
		return nil
	}
	actual := mediaType(contentType)
	if actual == "" && looksLikeJSON(body) {
		actual = "application/json"
	}
	if !isJSON(actual) {
		return nil
	}
	documentedType, ok := pickMedia(content, actual)
	if !ok {
		return []Problem{{Kind: KindContentType, Message: fmt.Sprintf("the content type %s is not documented for %s %s with status %s (documented: %s)", actual, method, r.template, code, documented(sortedKeys(content)))}}
	}
	media, _ := content[documentedType].(map[string]any)
	if _, has := media["schema"]; !has {
		return nil
	}
	if len(bytes.TrimSpace(body)) == 0 {
		if status == 204 || status == 304 {
			return nil // these never have a body
		}
		return []Problem{{Kind: KindBody, Message: "empty, but the document describes a JSON body"}}
	}
	value, err := decodeJSON(body)
	if err != nil {
		return []Problem{{Kind: KindBody, Message: "not valid JSON: " + err.Error()}}
	}
	at = append(at, "content", documentedType, "schema")
	schema, err := s.schemaAt(at)
	if err != nil {
		return []Problem{{Kind: KindSpec, Message: fmt.Sprintf("the schema at %s cannot be used: %v", pointerText(at), err)}}
	}
	var failure *jsonschema.ValidationError
	if err := schema.Validate(value); errors.As(err, &failure) {
		return tidy(problems(failure))
	} else if err != nil {
		return []Problem{{Kind: KindBody, Message: err.Error()}}
	}
	return nil
}

// requestPaths returns the URL's path as it was sent and, if that differs,
// with its percent-escapes decoded.
func requestPaths(requestURL string) ([]string, error) {
	u, err := url.Parse(strings.TrimSpace(requestURL))
	if err != nil {
		return nil, err
	}
	escaped, decoded := u.EscapedPath(), u.Path
	if escaped == "" {
		escaped, decoded = "/", "/"
	}
	if decoded == escaped {
		return []string{escaped}, nil
	}
	return []string{escaped, decoded}, nil
}

// match finds the path template for a request path. A template below one of
// its servers' base paths wins over one that only fits without the base
// path (a local server often has none); then the template with more literal
// text wins, so "/pets/mine" beats "/pets/{petId}".
func (s *Spec) match(paths []string) *route {
	var best *route
	bestExact := false
	consider := func(r *route, exact bool) {
		if best == nil || exact && !bestExact || exact == bestExact && r.literal > best.literal {
			best, bestExact = r, exact
		}
	}
	for _, r := range s.routes {
		for _, path := range paths {
			for _, pattern := range r.exact {
				if pattern.MatchString(path) {
					consider(r, true)
				}
			}
			if r.loose.MatchString(path) {
				consider(r, false)
			}
		}
	}
	return best
}

var httpMethods = []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"}

func (r *route) methods() []string {
	var out []string
	for _, method := range httpMethods {
		if _, ok := r.item[method].(map[string]any); ok {
			out = append(out, strings.ToUpper(method))
		}
	}
	return out
}

func pickResponse(responses map[string]any, status int) (string, bool) {
	exact, class := fmt.Sprint(status), fmt.Sprintf("%dXX", status/100)
	for _, want := range []string{exact, class, "default"} {
		for code := range responses {
			if strings.EqualFold(strings.TrimSpace(code), want) {
				return code, true
			}
		}
	}
	return "", false
}

func statusKeys(responses map[string]any) []string {
	var keys []string
	for _, key := range sortedKeys(responses) {
		if !strings.HasPrefix(key, "x-") {
			keys = append(keys, key)
		}
	}
	return keys
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func documented(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

func mediaType(contentType string) string {
	parsed, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		parsed, _, _ = strings.Cut(contentType, ";")
	}
	return strings.ToLower(strings.TrimSpace(parsed))
}

func isJSON(media string) bool {
	return media == "application/json" || media == "text/json" || strings.HasSuffix(media, "+json")
}

func looksLikeJSON(body []byte) bool {
	trimmed := bytes.TrimSpace(body)
	return len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[')
}

// pickMedia finds the documented media type for an actual one: the same
// type, then a range such as "application/*", then "*/*".
func pickMedia(content map[string]any, actual string) (string, bool) {
	family, _, _ := strings.Cut(actual, "/")
	for _, want := range []string{actual, family + "/*", "*/*"} {
		for _, key := range sortedKeys(content) {
			if mediaType(key) == want {
				return key, true
			}
		}
	}
	return "", false
}

func decodeJSON(body []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("there is text after the JSON value")
	}
	return value, nil
}

var english = message.NewPrinter(language.English)

// problems flattens the validator's tree of causes into the failures
// themselves.
func problems(e *jsonschema.ValidationError) []Problem {
	at := instancePath(e.InstanceLocation)
	problem := func(format string, args ...any) []Problem {
		return []Problem{{Kind: KindBody, Path: at, Message: fmt.Sprintf(format, args...)}}
	}
	switch k := e.ErrorKind.(type) {
	case *kind.Schema, *kind.Group, *kind.Reference, *kind.AllOf:
		var out []Problem
		for _, cause := range e.Causes {
			out = append(out, problems(cause)...)
		}
		if len(out) == 0 {
			return problem("does not fit the schema")
		}
		return out
	case *kind.AnyOf:
		return alternatives(e, at)
	case *kind.OneOf:
		if len(k.Subschemas) > 0 {
			return problem("fits %d of the alternatives, but must fit exactly one", len(k.Subschemas))
		}
		return alternatives(e, at)
	case *kind.Type:
		return problem("expected %s, got %s", strings.Join(nullLast(k.Want), " or "), k.Got)
	case *kind.Required:
		return problem("missing required %s", quoted("property", "properties", k.Missing))
	case *kind.AdditionalProperties:
		return problem("unexpected %s", quoted("property", "properties", k.Properties))
	case *kind.Enum:
		return problem("expected one of %s, got %s", list(k.Want), show(k.Got))
	case *kind.Const:
		return problem("expected %s, got %s", show(k.Want), show(k.Got))
	case *kind.Format:
		return problem("%s is not a valid %s", show(k.Got), k.Want)
	case *kind.MinLength:
		return problem("shorter than %d characters (has %d)", k.Want, k.Got)
	case *kind.MaxLength:
		return problem("longer than %d characters (has %d)", k.Want, k.Got)
	case *kind.MinItems:
		return problem("fewer than %d items (has %d)", k.Want, k.Got)
	case *kind.MaxItems:
		return problem("more than %d items (has %d)", k.Want, k.Got)
	case *kind.MinProperties:
		return problem("fewer than %d properties (has %d)", k.Want, k.Got)
	case *kind.MaxProperties:
		return problem("more than %d properties (has %d)", k.Want, k.Got)
	case *kind.UniqueItems:
		return problem("items %d and %d are the same, but items must be unique", k.Duplicates[0], k.Duplicates[1])
	case *kind.Pattern:
		return problem("%s does not match the pattern %s", show(k.Got), k.Want)
	case *kind.Minimum:
		return problem("expected at least %s, got %s", number(k.Want), number(k.Got))
	case *kind.Maximum:
		return problem("expected at most %s, got %s", number(k.Want), number(k.Got))
	case *kind.ExclusiveMinimum:
		return problem("expected more than %s, got %s", number(k.Want), number(k.Got))
	case *kind.ExclusiveMaximum:
		return problem("expected less than %s, got %s", number(k.Want), number(k.Got))
	case *kind.MultipleOf:
		return problem("expected a multiple of %s, got %s", number(k.Want), number(k.Got))
	case *kind.FalseSchema:
		return problem("not allowed here")
	case *kind.Not:
		return problem("fits a schema it must not fit")
	}
	return problem("%s", e.ErrorKind.LocalizedString(english))
}

// alternatives reports a value that fits none of the schemas of an anyOf or
// oneOf. Alternatives for another type altogether say nothing useful, so when
// only one alternative is for the value's type, its problems are reported as
// they are.
func alternatives(e *jsonschema.ValidationError, at string) []Problem {
	var candidates [][]Problem
	var wanted []string
	var got string
	for _, cause := range e.Causes {
		// An alternative for another type altogether says nothing useful.
		if k := typeError(cause); k != nil && instancePath(cause.InstanceLocation) == at {
			wanted, got = append(wanted, k.Want...), k.Got
			continue
		}
		candidates = append(candidates, problems(cause))
	}
	switch {
	case len(candidates) == 1:
		return candidates[0]
	case len(candidates) == 0 && len(wanted) > 0:
		return []Problem{{Kind: KindBody, Path: at, Message: fmt.Sprintf("expected %s, got %s", strings.Join(nullLast(unique(wanted)), " or "), got)}}
	case len(candidates) == 0:
		return []Problem{{Kind: KindBody, Path: at, Message: "fits none of the alternatives"}}
	}
	closest := candidates[0]
	for _, c := range candidates[1:] {
		if len(c) < len(closest) {
			closest = c
		}
	}
	sortProblems(closest)
	return []Problem{{Kind: KindBody, Path: at, Message: fmt.Sprintf("fits none of the %d alternatives (closest: %s)", len(e.Causes), closest[0])}}
}

// typeError returns the type mismatch that alone made an alternative fail.
func typeError(e *jsonschema.ValidationError) *kind.Type {
	switch k := e.ErrorKind.(type) {
	case *kind.Type:
		return k
	case *kind.Schema, *kind.Group, *kind.Reference, *kind.AllOf:
		if len(e.Causes) == 1 && len(e.Causes[0].InstanceLocation) == len(e.InstanceLocation) {
			return typeError(e.Causes[0])
		}
	}
	return nil
}

func number(r *big.Rat) string {
	if r.IsInt() {
		return r.Num().String()
	}
	value, _ := r.Float64()
	return strconv.FormatFloat(value, 'g', -1, 64)
}

// nullLast orders type names as people say them: "string or null".
func nullLast(types []string) []string {
	out := make([]string, 0, len(types))
	for _, name := range types {
		if name != "null" {
			out = append(out, name)
		}
	}
	if len(out) < len(types) {
		out = append(out, "null")
	}
	return out
}

func unique(values []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func instancePath(tokens []string) string {
	var sb strings.Builder
	for _, token := range tokens {
		sb.WriteString("/" + strings.NewReplacer("~", "~0", "/", "~1").Replace(token))
	}
	return sb.String()
}

func quoted(one, many string, names []string) string {
	sorted := append([]string{}, names...)
	sort.Strings(sorted)
	for i, name := range sorted {
		sorted[i] = fmt.Sprintf("%q", name)
	}
	if len(sorted) == 1 {
		return one + " " + sorted[0]
	}
	return many + " " + strings.Join(sorted, ", ")
}

// show writes a JSON value briefly.
func show(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	if text := string(data); len(text) <= 60 {
		return text
	}
	switch v.(type) {
	case map[string]any:
		return "an object"
	case []any:
		return "an array"
	}
	return string(data[:57]) + "..."
}

func list(values []any) string {
	shown := make([]string, 0, len(values))
	for i, v := range values {
		if i == 8 {
			shown = append(shown, fmt.Sprintf("... (%d more)", len(values)-i))
			break
		}
		shown = append(shown, show(v))
	}
	return strings.Join(shown, ", ")
}

func sortProblems(found []Problem) {
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].Path != found[j].Path {
			return found[i].Path < found[j].Path
		}
		return found[i].Message < found[j].Message
	})
}

// tidy sorts problems, drops repeats and keeps the list readable.
func tidy(found []Problem) []Problem {
	sortProblems(found)
	out := found[:0]
	for i, p := range found {
		if i == 0 || p != found[i-1] {
			out = append(out, p)
		}
	}
	if len(out) > maxProblems {
		more := len(out) - maxProblems
		out = append(out[:maxProblems], Problem{Kind: KindBody, Message: fmt.Sprintf("and %d more problems", more)})
	}
	return out
}
