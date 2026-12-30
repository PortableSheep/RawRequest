package importers

import (
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// bruBlock is one "name { ... }" or "name [ ... ]" section of a .bru file.
type bruBlock struct {
	Name  string
	Lines []string
}

// parseBlocks splits a .bru file. A block ends at the first closing bracket
// in column 0; its content is indented by two spaces.
func parseBlocks(content string) []bruBlock {
	var blocks []bruBlock
	var current *bruBlock
	end := "}"
	for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		line = strings.TrimRight(line, " \t")
		if current != nil {
			if line == end {
				blocks = append(blocks, *current)
				current = nil
				continue
			}
			current.Lines = append(current.Lines, strings.TrimPrefix(line, "  "))
			continue
		}
		if name, ok := strings.CutSuffix(line, "{"); ok {
			current, end = &bruBlock{Name: strings.TrimSpace(name)}, "}"
		} else if name, ok := strings.CutSuffix(line, "["); ok {
			current, end = &bruBlock{Name: strings.TrimSpace(name)}, "]"
		}
	}
	return blocks
}

func (b bruBlock) text() string { return strings.Trim(strings.Join(b.Lines, "\n"), "\n") }

// pairs reads "key: value" lines, skipping disabled (~) ones. A value may
// span lines between triple quotes.
func (b bruBlock) pairs() []pair {
	var out []pair
	for i := 0; i < len(b.Lines); i++ {
		key, value, ok := cutKey(strings.TrimSpace(b.Lines[i]))
		if !ok {
			continue
		}
		if rest, multiline := strings.CutPrefix(value, "'''"); multiline {
			lines := []string{}
			if rest != "" {
				lines = append(lines, rest)
			}
			for i++; i < len(b.Lines) && strings.TrimSpace(b.Lines[i]) != "'''"; i++ {
				lines = append(lines, strings.TrimPrefix(b.Lines[i], "  "))
			}
			value = strings.Join(lines, "\n")
		}
		if !strings.HasPrefix(key, "~") {
			out = append(out, pair{strings.Trim(key, `"`), value})
		}
	}
	return out
}

func cutKey(line string) (key, value string, ok bool) {
	if strings.HasPrefix(line, `"`) { // quoted keys may contain colons
		if end := strings.Index(line[1:], `":`); end >= 0 {
			return line[:end+2], strings.TrimSpace(line[end+3:]), true
		}
	}
	key, value, ok = strings.Cut(line, ":")
	return strings.TrimSpace(key), strings.TrimSpace(value), ok
}

func (b bruBlock) get(names ...string) string {
	for _, p := range b.pairs() {
		for _, name := range names {
			if p.Key == name && p.Value != "" {
				return p.Value
			}
		}
	}
	return ""
}

var httpMethods = map[string]bool{"get": true, "post": true, "put": true, "delete": true, "patch": true, "head": true, "options": true, "trace": true, "connect": true}

func (d *document) parseBru(content string) (brunoFile, error) {
	file := brunoFile{InheritAuth: true}
	var bodyType, authType, variables string
	var query []pair
	pathValues := map[string]string{}
	blocks := parseBlocks(content)

	for _, b := range blocks {
		switch {
		case b.Name == "meta":
			file.Name, file.Kind = b.get("name"), b.get("type")
			file.Seq, _ = strconv.ParseFloat(b.get("seq"), 64)
		case httpMethods[b.Name] || b.Name == "http":
			file.Method, file.URL = strings.ToUpper(b.Name), b.get("url")
			if b.Name == "http" { // custom method
				file.Method = b.get("method")
			}
			bodyType, authType = b.get("body"), b.get("auth")
		case b.Name == "grpc":
			file.Method, file.URL = "GRPC", strings.TrimSuffix(b.get("url"), "/")+"/"+strings.TrimPrefix(b.get("method"), "/")
			authType = b.get("auth")
			if proto := b.get("protoPath"); proto != "" {
				file.Directives = append(file.Directives, "@proto "+proto)
			}
		case b.Name == "ws":
			file.Method, file.URL, authType = "WEBSOCKET", b.get("url"), b.get("auth")
		case b.Name == "headers" || b.Name == "metadata":
			file.Headers = append(file.Headers, b.pairs()...)
		case b.Name == "params:query" || b.Name == "query":
			query = b.pairs()
		case b.Name == "params:path":
			for _, p := range b.pairs() {
				pathValues[p.Key] = p.Value
			}
		case b.Name == "vars:pre-request":
			file.Vars = b.pairs()
		case b.Name == "vars:post-response":
			for _, p := range b.pairs() {
				file.Post = append(file.Post, "setVar("+quoteJS(p.Key)+", "+bodyExpression(p.Value)+");")
			}
		case b.Name == "script:pre-request":
			file.Pre = append(file.Pre, b.text())
		case b.Name == "script:post-response" || b.Name == "tests":
			file.Post = append(file.Post, b.text())
		case b.Name == "assert":
			for _, p := range b.pairs() {
				operator, value, _ := strings.Cut(p.Value, " ")
				if !regexp.MustCompile(`^(eq|neq|[gl]te?|in|notIn|contains|notContains|length|matches|notMatches|startsWith|endsWith|between|is[A-Z]\w*)$`).MatchString(operator) {
					operator, value = "eq", p.Value
				}
				file.Post = append(file.Post, d.assertionScript(p.Key, operator, value))
			}
		case b.Name == "docs":
			file.Comments = append(file.Comments, b.text())
		case b.Name == "body:graphql:vars":
			variables = b.text()
		case b.Name == "settings":
			if b.get("followRedirects") == "false" {
				file.Directives = append(file.Directives, "@no-redirect")
			}
			if ms, err := strconv.Atoi(b.get("timeout")); err == nil && ms > 0 {
				file.Directives = append(file.Directives, "@timeout "+strconv.Itoa(ms))
			}
		}
	}

	for _, b := range blocks { // needs the method block's choices
		if kind, ok := strings.CutPrefix(b.Name, "auth:"); ok && (kind == authType || authType == "") && kind != "none" {
			file.Auth = d.authFrom(kind, file.Name, b.get)
		}
		if kind, ok := strings.CutPrefix(b.Name, "body"); ok && kind != ":graphql:vars" {
			kind = strings.TrimPrefix(kind, ":")
			if kind == "" || bodyType == "" || kind == strings.NewReplacer("formUrlEncoded", "form-urlencoded", "multipartForm", "multipart-form").Replace(bodyType) || file.Method == "GRPC" || file.Method == "WEBSOCKET" {
				d.bruBody(&file.request, kind, b, variables)
			}
		}
	}
	file.InheritAuth = authType == "inherit"
	if file.URL == "" && file.Kind != "" && file.Kind != "folder" && file.Kind != "collection" {
		return file, errors.New("it has no URL or method")
	}
	file.setPathParams(pathValues)
	file.addQuery(query)
	return file, nil
}

func (d *document) bruBody(r *request, kind string, b bruBlock, variables string) {
	switch kind {
	case "form-urlencoded":
		r.setForm(b.pairs())
	case "multipart-form":
		var parts []formPart
		for _, p := range b.pairs() {
			part := formPart{Name: p.Key, Value: p.Value}
			if m := regexp.MustCompile(`^(.*?)\s*@contentType\(([^)]*)\)$`).FindStringSubmatch(p.Value); m != nil {
				part.Value, part.ContentType = m[1], m[2]
			}
			if m := regexp.MustCompile(`^@file\((.*)\)$`).FindStringSubmatch(part.Value); m != nil {
				for _, path := range strings.Split(m[1], "|") {
					parts = append(parts, formPart{Name: p.Key, File: path, ContentType: part.ContentType})
				}
				continue
			}
			parts = append(parts, part)
		}
		r.setMultipart(parts)
	case "file":
		for _, p := range b.pairs() {
			if m := regexp.MustCompile(`@file\(([^)]*)\)`).FindStringSubmatch(p.Value); m != nil {
				r.Body = "< " + m[1]
				break
			}
		}
	case "graphql":
		r.setGraphQL(b.text(), variables)
	case "grpc", "ws":
		content := b.get("content")
		if content == "" {
			content = b.text()
		}
		r.Body = strings.TrimSpace(content)
	default:
		r.Body = b.text()
		r.defaultBodyType(kind)
	}
}

func (r *request) defaultBodyType(kind string) {
	types := map[string]string{"json": "application/json", "xml": "application/xml", "text": "text/plain", "sparql": "application/sparql-query"}
	if t := types[kind]; t != "" && r.Body != "" {
		r.defaultHeader("Content-Type", t)
	}
}

func (d *document) bruEnvironment(env *environment, content string) {
	for _, b := range parseBlocks(content) {
		switch b.Name {
		case "vars":
			env.Vars = append(env.Vars, b.pairs()...)
		case "vars:secret":
			for _, line := range b.Lines {
				if key := strings.Trim(strings.TrimSpace(line), ","); key != "" && !strings.HasPrefix(key, "~") {
					d.addSecret(env, key)
				}
			}
		}
	}
}

func quoteJS(s string) string {
	data, _ := json.Marshal(s)
	return string(data)
}

// bodyExpression keeps a missing field from throwing inside res.body.a.b.
func bodyExpression(expression string) string {
	expression = strings.TrimSpace(expression)
	if rest, ok := strings.CutPrefix(expression, "res("); ok { // JSONata-like query
		return "res.body." + strings.TrimSuffix(strings.Trim(rest, `'"`), `')`)
	}
	return expression
}

func assertionValue(value string) string {
	value = strings.TrimSpace(value)
	if _, err := strconv.ParseFloat(value, 64); err == nil || value == "true" || value == "false" || value == "null" {
		return value
	}
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
		value = value[1 : len(value)-1]
	}
	return quoteJS(value)
}
