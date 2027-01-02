package importers

import (
	"fmt"
	"net/url"
	"strings"
)

// openAPI converts OpenAPI 3.x and Swagger 2.0 descriptions.
type openAPI struct {
	*document
	root     object
	declared map[string]bool
	baseURL  string            // value of {{baseUrl}}
	bases    map[string]string // other server addresses and their variables
}

func readOpenAPI(root object) *document {
	o := &openAPI{document: &document{Source: "OpenAPI", Title: root.obj("info").str("title")}, root: root, declared: map[string]bool{}, bases: map[string]string{}}
	o.servers()
	paths := root.obj("paths")
	// Group by tag, but keep each path's operations together.
	groups := map[string][]request{}
	for _, path := range sortedKeys(paths) {
		item := o.resolve(paths[path])
		for _, method := range []string{"get", "post", "put", "patch", "delete", "head", "options", "trace"} {
			if op := item.obj(method); op != nil {
				r := o.operation(path, method, item, op)
				groups[r.Group] = append(groups[r.Group], r)
			}
		}
	}
	for _, group := range sortedKeys(groups) {
		o.Requests = append(o.Requests, groups[group]...)
	}
	return o.document
}

func (o *openAPI) servers() {
	urls := serverURLs(o.root)                  // name, url
	if host := o.root.str("host"); host != "" { // Swagger 2
		scheme := "https"
		if schemes := o.root.list("schemes"); len(schemes) > 0 && !strings.Contains(joined(o.root["schemes"], ","), "https") {
			scheme = text(schemes[0])
		}
		urls = append(urls, pair{"", scheme + "://" + host + o.root.str("basePath")})
	}
	if len(urls) == 0 || strings.HasPrefix(urls[0].Value, "/") {
		o.warn("The description has no full server address. Set @baseUrl at the top of the file.")
	}
	if len(urls) == 0 {
		urls = []pair{{"", "http://localhost"}}
	}
	o.baseURL = strings.TrimSuffix(urls[0].Value, "/")
	o.Vars = append(o.Vars, pair{"baseUrl", o.baseURL})
	if len(urls) > 1 {
		for i, u := range urls {
			name := u.Key
			if name == "" || len(name) > 30 {
				name = fmt.Sprintf("server%d", i+1)
			}
			o.Envs = append(o.Envs, environment{Name: name, Vars: []pair{{"baseUrl", strings.TrimSuffix(u.Value, "/")}}})
		}
	}
}

func serverURLs(owner object) []pair {
	var urls []pair
	for _, server := range owner.objects("servers") {
		url := server.str("url")
		for name, spec := range server.obj("variables") {
			if v, ok := asObject(spec); ok {
				url = strings.ReplaceAll(url, "{"+name+"}", v.str("default"))
			}
		}
		urls = append(urls, pair{server.str("description"), url})
	}
	return urls
}

// base returns the placeholder for an operation's server. Servers listed on
// the operation win over the path's, which win over the description's.
func (o *openAPI) base(path string, item, op object) string {
	servers := serverURLs(op)
	if len(servers) == 0 {
		servers = serverURLs(item)
	}
	if len(servers) == 0 {
		return "{{baseUrl}}"
	}
	if len(servers) > 1 {
		o.warn("%s lists several servers of its own; only the first is used.", path)
	}
	address := servers[0].Value
	if root, err := url.Parse(o.baseURL); err == nil {
		if ref, err := url.Parse(address); err == nil && !ref.IsAbs() {
			address = root.ResolveReference(ref).String()
		}
	}
	address = strings.TrimSuffix(address, "/")
	if address == o.baseURL {
		return "{{baseUrl}}"
	}
	name, known := o.bases[address]
	if !known {
		name = fmt.Sprintf("baseUrl%d", len(o.bases)+2)
		o.bases[address] = name
		o.Vars = append(o.Vars, pair{name, address})
		if len(o.Envs) > 0 {
			o.warn("@%s is the same in every environment, because %s has its own server.", name, path)
		}
	}
	return "{{" + name + "}}"
}

// resolve follows local $ref pointers.
func (o *openAPI) resolve(v any) object {
	m, _ := asObject(v)
	for hops := 0; hops < 20; hops++ {
		ref := m.str("$ref")
		if ref == "" {
			return m
		}
		pointer, local := strings.CutPrefix(ref, "#/")
		if !local {
			o.warn("References to other files are not followed (%s).", ref)
			return nil
		}
		target := o.root
		for _, part := range strings.Split(pointer, "/") {
			target = target.obj(strings.NewReplacer("~1", "/", "~0", "~").Replace(part))
		}
		m = target
	}
	return m
}

func (o *openAPI) operation(path, method string, item, op object) request {
	r := request{Name: op.str("summary", "operationId"), Method: method, Group: ""}
	if r.Name == "" {
		r.Name = strings.ToUpper(method) + " " + path
	}
	if tags := op.list("tags"); len(tags) > 0 {
		r.Group = text(tags[0])
	}
	if note := op.str("description"); note != "" && note != r.Name {
		r.Comments = append(r.Comments, note)
	}
	r.Operation = operationKey(method, path)
	if id := strings.Join(strings.Fields(op.str("operationId")), " "); id != "" {
		r.Operation += " " + id
	}
	r.URL = o.base(path, item, op) + urlPath(path)

	var query, form, optional []pair
	var cookies []string
	seen := map[string]bool{}
	for _, raw := range append(append([]any{}, op.list("parameters")...), item.list("parameters")...) {
		p := o.resolve(raw)
		name, in := p.str("name"), p.str("in")
		if name == "" && in != "body" || seen[in+name] {
			continue // the operation's own parameter wins over the path's
		}
		seen[in+name] = true
		value := text(o.parameterExample(p))
		switch in {
		case "path":
			if !o.declared[name] {
				o.declared[name] = true
				o.Vars = append(o.Vars, pair{name, value})
			}
		case "query":
			if p.flag("required") {
				query = append(query, pair{name, value})
			} else {
				optional = append(optional, pair{name, value})
			}
		case "header":
			if p.flag("required") {
				r.Headers = append(r.Headers, pair{name, value})
			}
		case "cookie":
			cookies = append(cookies, name+"="+value)
		case "formData":
			form = append(form, pair{name, value})
		case "body":
			r.Body = text(o.example(p["schema"], 0))
			r.defaultHeader("Content-Type", "application/json")
		}
	}
	r.addQuery(query)
	if len(optional) > 0 {
		names := make([]string, len(optional))
		for i, p := range optional {
			names[i] = p.Key + "=" + p.Value
		}
		r.Comments = append(r.Comments, "Optional query parameters: "+strings.Join(names, "&"))
	}
	if len(cookies) > 0 {
		r.addCookie(strings.Join(cookies, "; "))
	}
	if form != nil {
		if strings.Contains(joined(op["consumes"], ","), "multipart") {
			r.setMultipart(formParts(form))
		} else {
			r.setForm(form)
		}
	}
	o.requestBody(&r, o.resolve(op["requestBody"]))
	if accept := o.responseType(op); accept != "" {
		r.defaultHeader("Accept", accept)
	}
	o.security(&r, op)
	return r
}

// addCookie extends the request's Cookie header.
func (r *request) addCookie(cookie string) {
	for i, h := range r.Headers {
		if strings.EqualFold(h.Key, "Cookie") {
			r.Headers[i].Value += "; " + cookie
			return
		}
	}
	r.Headers = append(r.Headers, pair{"Cookie", cookie})
}

func formParts(fields []pair) []formPart {
	parts := make([]formPart, len(fields))
	for i, f := range fields {
		parts[i] = formPart{Name: f.Key, Value: f.Value}
	}
	return parts
}

func (o *openAPI) parameterExample(p object) any {
	if v, ok := p["example"]; ok {
		return v
	}
	for _, name := range sortedKeys(p.obj("examples")) {
		if v, ok := o.resolve(p.obj("examples")[name])["value"]; ok {
			return v
		}
	}
	if schema, ok := p["schema"]; ok {
		return first(o.example(schema, 0))
	}
	return first(o.example(p, 0)) // Swagger 2 puts the type on the parameter
}

func first(v any) any {
	if list, ok := v.([]any); ok && len(list) > 0 {
		return list[0]
	}
	return v
}

func (o *openAPI) requestBody(r *request, body object) {
	content := body.obj("content")
	if len(content) == 0 {
		return
	}
	types := sortedKeys(content)
	mime := types[0]
	for _, t := range types {
		if strings.Contains(t, "json") {
			mime = t
			break
		}
	}
	media := content.obj(mime)
	example, ok := media["example"]
	if !ok {
		for _, name := range sortedKeys(media.obj("examples")) {
			if example, ok = o.resolve(media.obj("examples")[name])["value"]; ok {
				break
			}
		}
	}
	if !ok {
		example = o.example(media["schema"], 0)
	}
	fields, _ := asObject(example)
	switch {
	case strings.HasPrefix(mime, "multipart/"):
		properties := o.resolve(media["schema"]).obj("properties")
		var parts []formPart
		for _, name := range sortedKeys(fields) {
			part := formPart{Name: name, Value: text(fields[name])}
			if o.resolve(properties[name]).str("format") == "binary" {
				part.File = "./choose-a-file"
			}
			parts = append(parts, part)
		}
		r.setMultipart(parts)
	case mime == "application/x-www-form-urlencoded":
		var form []pair
		for _, name := range sortedKeys(fields) {
			form = append(form, pair{name, text(fields[name])})
		}
		r.setForm(form)
	default:
		r.Body = text(example)
		if _, isText := example.(string); isText && strings.Contains(mime, "json") {
			r.Body = quoteJS(text(example))
		}
		r.defaultHeader("Content-Type", mime)
	}
}

func (o *openAPI) responseType(op object) string {
	responses := op.obj("responses")
	for _, status := range sortedKeys(responses) {
		if strings.HasPrefix(status, "2") {
			for _, mime := range sortedKeys(o.resolve(responses[status]).obj("content")) {
				return mime
			}
		}
	}
	return ""
}

const maxExampleDepth = 6

// example builds a value that fits a schema.
func (o *openAPI) example(raw any, depth int) any {
	schema := o.resolve(raw)
	for _, key := range []string{"example", "default", "const"} {
		if v, ok := schema[key]; ok {
			return v
		}
	}
	for _, key := range []string{"examples", "enum"} {
		if list := schema.list(key); len(list) > 0 {
			return list[0]
		}
	}
	if depth > maxExampleDepth { // recursive schema
		return nil
	}
	for _, key := range []string{"oneOf", "anyOf"} {
		if list := schema.list(key); len(list) > 0 {
			return o.example(list[0], depth+1)
		}
	}
	kind := schema.str("type")
	if list := schema.list("type"); len(list) > 0 { // 3.1: ["string", "null"]
		kind = text(list[0])
	}
	if schema["properties"] != nil || schema["allOf"] != nil || kind == "object" {
		out := map[string]any{}
		for _, part := range schema.list("allOf") {
			if m, ok := asObject(o.example(part, depth+1)); ok {
				for k, v := range m {
					out[k] = v
				}
			}
		}
		for name, property := range schema.obj("properties") {
			if p := o.resolve(property); !p.flag("readOnly") {
				out[name] = o.example(property, depth+1)
			}
		}
		return out
	}
	switch kind {
	case "array":
		if item := o.example(schema["items"], depth+1); item != nil {
			return []any{item}
		}
		return []any{}
	case "integer":
		return 1
	case "number":
		return 1.5
	case "boolean":
		return true
	case "string":
		formats := map[string]string{
			"date": "2025-01-31", "date-time": "2025-01-31T12:00:00Z", "uuid": "00000000-0000-4000-8000-000000000000",
			"email": "user@example.com", "uri": "https://example.com", "ipv4": "192.0.2.1",
		}
		if v, ok := formats[schema.str("format")]; ok {
			return v
		}
		return "string"
	}
	return nil
}

func (o *openAPI) security(r *request, op object) {
	requirements, own := op["security"].([]any)
	if !own {
		requirements = o.root.list("security")
	}
	if len(requirements) == 0 {
		return
	}
	names, _ := asObject(requirements[0])
	schemes := o.root.obj("components").obj("securitySchemes")
	if schemes == nil {
		schemes = o.root.obj("securityDefinitions")
	}
	for _, name := range sortedKeys(names) {
		scheme := o.resolve(schemes[name])
		kind := strings.ToLower(scheme.str("type"))
		if kind == "http" {
			kind = strings.ToLower(scheme.str("scheme"))
		}
		switch kind {
		case "bearer", "openidconnect":
			r.Auth = []string{"bearer", "{{token}}"}
		case "basic":
			r.Auth = []string{"basic", "{{username}}", "{{password}}"}
		case "digest":
			r.Auth = []string{"digest", "{{username}}", "{{password}}"}
		case "apikey":
			if scheme.str("in") == "cookie" {
				r.addCookie(scheme.str("name") + "={{apiKey}}")
				o.warn("Requests need credentials: define {{apiKey}}, which they send as a cookie, or replace it with {{secret:name}}.")
				return
			}
			r.Auth = []string{"apikey", scheme.str("name"), "{{apiKey}}"}
			if scheme.str("in") == "query" {
				r.Auth = append(r.Auth, "query")
			}
		case "oauth2":
			r.Auth = o.oauthFlow(scheme, strings.TrimSpace(joined(names[name], " ")))
		default:
			o.warn("The security scheme %q was not converted.", name)
			continue
		}
		o.warn("Requests need credentials: define the variables used in their @auth lines, or replace them with {{secret:name}}.")
		return
	}
}

func (o *openAPI) oauthFlow(scheme object, scope string) []string {
	flows := scheme.obj("flows")
	grant, flow := "", object(nil)
	for _, option := range []pair{{"clientCredentials", "client_credentials"}, {"authorizationCode", "authorization_code"}, {"password", "password"}} {
		if f := flows.obj(option.Key); f != nil {
			grant, flow = option.Value, f
			break
		}
	}
	if flow == nil && scheme.str("tokenUrl") != "" { // Swagger 2
		grants := map[string]string{"application": "client_credentials", "accessCode": "authorization_code", "password": "password"}
		grant, flow = grants[scheme.str("flow")], scheme
	}
	if flow == nil || grant == "" {
		return []string{"bearer", "{{token}}"}
	}
	user, password := onlyFor(grant, "password", "{{username}}"), onlyFor(grant, "password", "{{password}}")
	return keyed("oauth2", "grant", grant, "token_url", flow.str("tokenUrl"), "auth_url", onlyFor(grant, "authorization_code", flow.str("authorizationUrl")),
		"client_id", "{{clientId}}", "client_secret", "{{clientSecret}}", "username", user, "password", password, "scope", scope)
}
