package importers

import (
	"fmt"
	"strings"
)

// ParsePostmanCollection converts a Postman Collection (v2.0 or v2.1) export.
func ParsePostmanCollection(data []byte) (*ImportResult, error) {
	doc, err := readPostman(data)
	if err != nil {
		return nil, err
	}
	return doc.result(), nil
}

func readPostman(data []byte) (*document, error) {
	root, err := decode(data)
	if err != nil {
		return nil, fmt.Errorf("invalid Postman collection: %w", err)
	}
	doc := &document{Source: "Postman", Title: root.obj("info").str("name")}
	for _, v := range root.objects("variable") {
		if !v.flag("disabled") {
			doc.Vars = append(doc.Vars, pair{v.str("key", "id"), v.str("value")})
		}
	}
	doc.postmanItems(root.objects("item"), postmanScope{}.within(doc, "", root))
	return doc, nil
}

// postmanScope is what a folder passes on to the requests inside it.
type postmanScope struct {
	group     string
	auth      []string
	pre, post []string
}

func (s postmanScope) within(d *document, name string, item object) postmanScope {
	next := postmanScope{group: s.group, auth: s.auth}
	if name != "" {
		next.group = strings.TrimPrefix(s.group+"/"+name, "/")
	}
	if auth := item.obj("auth"); auth != nil {
		next.auth = d.postmanAuth(auth, name)
	}
	pre, post := postmanScripts(item)
	next.pre = append(append([]string{}, s.pre...), pre...)
	next.post = append(append([]string{}, s.post...), post...)
	return next
}

func (d *document) postmanItems(items []object, scope postmanScope) {
	for _, item := range items {
		name := item.str("name")
		if _, isFolder := item["item"]; isFolder {
			d.postmanItems(item.objects("item"), scope.within(d, name, item))
			continue
		}
		if url, short := item["request"].(string); short {
			d.Requests = append(d.Requests, request{Name: name, Group: scope.group, Method: "GET", URL: url, Auth: scope.auth})
			continue
		}
		source := item.obj("request")
		if source == nil {
			continue
		}
		own := scope.within(d, "", item)
		r := request{Name: name, Group: scope.group, Method: source.str("method"), Auth: own.auth, Pre: own.pre, Post: own.post}
		if auth := source.obj("auth"); auth != nil {
			r.Auth = d.postmanAuth(auth, name)
		}
		if note := description(source["description"]); note != "" {
			r.Comments = append(r.Comments, note)
		}
		r.postmanURL(source["url"])
		for _, h := range source.objects("header") {
			if !h.flag("disabled") {
				r.Headers = append(r.Headers, pair{h.str("key"), h.str("value")})
			}
		}
		d.postmanBody(&r, source.obj("body"))
		if len(item.list("response")) > 0 {
			d.warn("Saved example responses were not imported.")
		}
		settings := item.obj("protocolProfileBehavior")
		if follow, set := settings["followRedirects"].(bool); set && !follow {
			r.Directives = append(r.Directives, "@no-redirect")
		}
		if strict, set := settings["strictSSL"].(bool); set && !strict {
			r.Directives = append(r.Directives, "@insecure")
		}
		d.Requests = append(d.Requests, r)
	}
}

func description(v any) string {
	if m, ok := asObject(v); ok {
		return m.str("content")
	}
	return text(v)
}

func (r *request) postmanURL(raw any) {
	url, ok := asObject(raw)
	if !ok {
		r.URL = text(raw)
		return
	}
	r.URL = url.str("raw")
	if r.URL == "" {
		if protocol := url.str("protocol"); protocol != "" {
			r.URL = protocol + "://"
		}
		r.URL += joined(url["host"], ".")
		if port := url.str("port"); port != "" {
			r.URL += ":" + port
		}
		r.URL += "/" + joined(url["path"], "/")
		var query []pair
		for _, q := range url.objects("query") {
			if !q.flag("disabled") {
				query = append(query, pair{q.str("key"), q.str("value")})
			}
		}
		r.addQuery(query)
	}
	values := map[string]string{}
	for _, v := range url.objects("variable") {
		values[v.str("key", "id")] = v.str("value")
	}
	r.setPathParams(values)
}

func joined(v any, separator string) string {
	list, ok := v.([]any)
	if !ok {
		return text(v)
	}
	parts := make([]string, len(list))
	for i, item := range list {
		parts[i] = text(item)
	}
	return strings.Join(parts, separator)
}

func (d *document) postmanBody(r *request, body object) {
	if body == nil || body.flag("disabled") {
		return
	}
	switch body.str("mode") {
	case "raw":
		r.Body = body.str("raw")
		types := map[string]string{"json": "application/json", "xml": "application/xml", "html": "text/html", "javascript": "application/javascript", "text": "text/plain"}
		if t := types[body.obj("options").obj("raw").str("language")]; t != "" && r.Body != "" {
			r.defaultHeader("Content-Type", t)
		}
	case "urlencoded":
		var fields []pair
		for _, f := range body.objects("urlencoded") {
			if !f.flag("disabled") {
				fields = append(fields, pair{f.str("key"), f.str("value")})
			}
		}
		r.setForm(fields)
	case "formdata":
		var parts []formPart
		for _, f := range body.objects("formdata") {
			if f.flag("disabled") {
				continue
			}
			if f.str("type") != "file" {
				parts = append(parts, formPart{Name: f.str("key"), Value: f.str("value"), ContentType: f.str("contentType")})
				continue
			}
			files := f.list("src")
			if files == nil {
				files = []any{f["src"]}
			}
			for _, file := range files {
				path := text(file)
				if path == "" {
					path = "./choose-a-file"
					d.warn("%q uploads a file whose path was not in the export. Set it in the request body.", r.Name)
				}
				parts = append(parts, formPart{Name: f.str("key"), File: path, ContentType: f.str("contentType")})
			}
		}
		r.setMultipart(parts)
	case "file":
		path := body.obj("file").str("src")
		if path == "" {
			path = "./choose-a-file"
			d.warn("%q uploads a file whose path was not in the export. Set it in the request body.", r.Name)
		}
		r.Body = "< " + path
	case "graphql":
		r.setGraphQL(body.obj("graphql").str("query"), body.obj("graphql").str("variables"))
	case "":
	default:
		d.warn("%q has a %q body, which could not be converted.", r.Name, body.str("mode"))
	}
}

func (d *document) postmanAuth(auth object, where string) []string {
	kind := auth.str("type")
	params := object{}
	// v2.1 lists {key, value} entries; v2.0 has a plain object.
	for _, entry := range auth.objects(kind) {
		params[entry.str("key")] = entry["value"]
	}
	if fields := auth.obj(kind); fields != nil {
		params = fields
	}
	if kind == "oauth2" && params.str("addTokenTo") == "queryParams" {
		d.warn("%q sent its OAuth token in the URL. It is now sent in the Authorization header.", where)
	}
	if where == "" {
		where = d.Title
	}
	return d.authFrom(kind, where, params.str)
}

func postmanScripts(item object) (pre, post []string) {
	for _, event := range item.objects("event") {
		if event.flag("disabled") {
			continue
		}
		code := joined(event.obj("script")["exec"], "\n")
		switch event.str("listen") {
		case "prerequest":
			pre = append(pre, code)
		case "test":
			post = append(post, code)
		}
	}
	return pre, post
}

// readPostmanEnvironment converts an environment or globals export.
func readPostmanEnvironment(data []byte) (*document, error) {
	root, err := decode(data)
	if err != nil {
		return nil, fmt.Errorf("invalid Postman environment: %w", err)
	}
	doc := &document{Source: "Postman", Title: root.str("name")}
	if root.str("_postman_variable_scope") == "globals" {
		for _, v := range enabledValues(root) {
			doc.Vars = append(doc.Vars, pair{v.str("key"), v.str("value")})
		}
		return doc, nil
	}
	env := environment{Name: root.str("name")}
	for _, v := range enabledValues(root) {
		if v.str("type") == "secret" {
			doc.addSecret(&env, v.str("key"))
			continue
		}
		env.Vars = append(env.Vars, pair{v.str("key"), v.str("value")})
	}
	doc.Envs = []environment{env}
	return doc, nil
}

func enabledValues(root object) []object {
	var out []object
	for _, v := range root.objects("values") {
		if enabled, set := v["enabled"].(bool); !set || enabled {
			out = append(out, v)
		}
	}
	return out
}
