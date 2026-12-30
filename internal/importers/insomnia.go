package importers

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// readInsomnia converts an export: v4 JSON is a flat list of resources, v5
// YAML is a nested tree.
func readInsomnia(root object) *document {
	if len(root.list("resources")) > 0 {
		return readInsomniaV4(root)
	}
	doc := &document{Source: "Insomnia", Title: root.str("name")}
	environments := root.obj("environments")
	doc.insomniaVars(environments.obj("data"))
	for _, env := range environments.objects("subEnvironments") {
		doc.insomniaEnvironment(env)
	}
	doc.insomniaTree(root.objects("collection"), insomniaScope{})
	return doc
}

type insomniaScope struct {
	group     string
	auth      []string
	headers   []pair
	pre, post []string
}

func (s insomniaScope) within(d *document, folder object) insomniaScope {
	next := s
	next.group = strings.TrimPrefix(s.group+"/"+folder.str("name"), "/")
	if auth := folder.obj("authentication"); auth.str("type") != "" {
		next.auth = d.insomniaAuth(auth, folder.str("name"))
	}
	next.headers = append(append([]pair{}, s.headers...), d.insomniaPairs(folder.objects("headers"))...)
	pre, post := insomniaScripts(folder)
	next.pre, next.post = append(append([]string{}, s.pre...), pre...), append(append([]string{}, s.post...), post...)
	return next
}

func (d *document) insomniaTree(items []object, scope insomniaScope) {
	for _, item := range items {
		if _, isFolder := item["children"]; isFolder {
			d.insomniaTree(item.objects("children"), scope.within(d, item))
			continue
		}
		d.insomniaRequest(item, scope)
	}
}

func readInsomniaV4(root object) *document {
	doc := &document{Source: "Insomnia", Title: "Insomnia"}
	children := map[string][]object{}
	var workspaces []string
	base := map[string]bool{}
	for _, res := range root.objects("resources") {
		id, parent := res.str("_id"), res.str("parentId")
		switch res.str("_type") {
		case "workspace":
			workspaces = append(workspaces, id)
			if len(workspaces) == 1 {
				doc.Title = res.str("name")
			}
		case "environment":
			if strings.HasPrefix(parent, "wrk") || parent == "" {
				base[id] = true
			}
		}
		children[parent] = append(children[parent], res)
	}
	for _, list := range children {
		sort.SliceStable(list, func(i, j int) bool { return sortKey(list[i]) < sortKey(list[j]) })
	}
	var walk func(parent string, scope insomniaScope)
	walk = func(parent string, scope insomniaScope) {
		for _, res := range children[parent] {
			switch res.str("_type") {
			case "request_group":
				walk(res.str("_id"), scope.within(doc, res))
			case "request", "websocket_request", "grpc_request":
				doc.insomniaRequest(res, scope)
			case "environment":
				if base[res.str("_id")] {
					doc.insomniaVars(res.obj("data"))
					walk(res.str("_id"), scope)
				} else {
					doc.insomniaEnvironment(res)
				}
			}
		}
	}
	for _, id := range workspaces {
		walk(id, insomniaScope{})
	}
	return doc
}

func sortKey(res object) float64 {
	v, _ := strconv.ParseFloat(res.str("metaSortKey"), 64)
	return v
}

func (d *document) insomniaVars(data object) {
	d.addVars(d.flatten("", data))
}

func (d *document) insomniaEnvironment(env object) {
	d.Envs = append(d.Envs, environment{Name: env.str("name"), Vars: d.flatten("", env.obj("data"))})
}

// flatten turns nested values into dotted names: {api: {host}} -> api.host.
func (d *document) flatten(prefix string, data object) []pair {
	var out []pair
	for _, key := range sortedKeys(data) {
		if nested, ok := asObject(data[key]); ok {
			out = append(out, d.flatten(prefix+key+".", nested)...)
			continue
		}
		out = append(out, pair{prefix + key, d.insomniaText(text(data[key]))})
	}
	return out
}

var (
	insomniaVariable = regexp.MustCompile(`\{\{\s*(?:_\.)?([\w.-]+)\s*\}\}`)
	insomniaTag      = regexp.MustCompile(`\{%\s*(\w+)?.*?%\}`)
	insomniaFlagged  = regexp.MustCompile(`\{\{[^}]*\|[^}]*\}\}`)
)

// insomniaText converts {{ _.name }} and the template tags that have an
// equivalent.
func (d *document) insomniaText(value string) string {
	value = insomniaVariable.ReplaceAllString(value, "{{$1}}")
	value = insomniaTag.ReplaceAllStringFunc(value, func(tag string) string {
		switch insomniaTag.FindStringSubmatch(tag)[1] {
		case "uuid":
			return "{{$uuid}}"
		case "now", "timestamp":
			if strings.Contains(tag, "iso") {
				return "{{$isoTimestamp}}"
			}
			if strings.Contains(tag, "unix") {
				return "{{$timestamp}}"
			}
			return "{{$timestampMs}}"
		}
		d.warn("The template tag %s has no equivalent and was left as text.", tag)
		return tag
	})
	if insomniaFlagged.MatchString(value) {
		d.warn("Template filters such as %s are not supported.", insomniaFlagged.FindString(value))
	}
	return value
}

func (d *document) insomniaPairs(items []object) []pair {
	var out []pair
	for _, item := range enabled(items) {
		if name := item.str("name"); name != "" {
			out = append(out, pair{d.insomniaText(name), d.insomniaText(item.str("value"))})
		}
	}
	return out
}

func (d *document) insomniaRequest(item object, scope insomniaScope) {
	r := request{Name: item.str("name"), Group: scope.group, Method: item.str("method"), URL: d.insomniaText(item.str("url")), Auth: scope.auth}
	if note := item.str("description"); note != "" {
		r.Comments = append(r.Comments, note)
	} else if note := item.obj("meta").str("description"); note != "" {
		r.Comments = append(r.Comments, note)
	}
	if strings.HasPrefix(r.URL, "ws") || item.str("_type") == "websocket_request" {
		r.Method = "WEBSOCKET"
	}
	if item.str("_type") == "grpc_request" || item.str("protoMethodName") != "" {
		r.Method, r.URL = "GRPC", strings.TrimSuffix(r.URL, "/")+item.str("protoMethodName")
	}
	r.Headers = d.insomniaPairs(item.objects("headers"))
	for _, h := range scope.headers {
		r.defaultHeader(h.Key, h.Value)
	}
	path := map[string]string{}
	for _, p := range item.objects("pathParameters") {
		path[p.str("name")] = d.insomniaText(p.str("value"))
	}
	r.setPathParams(path)
	r.addQuery(d.insomniaPairs(item.objects("parameters")))
	if auth := item.obj("authentication"); auth.str("type") != "" && !auth.flag("disabled") {
		r.Auth = d.insomniaAuth(auth, r.Name)
	}
	d.insomniaBody(&r, item.obj("body"))
	pre, post := insomniaScripts(item)
	r.Pre, r.Post = append(append([]string{}, scope.pre...), pre...), append(append([]string{}, scope.post...), post...)
	follow := item.str("settingFollowRedirects") + item.obj("settings").str("followRedirects")
	if follow == "off" {
		r.Directives = append(r.Directives, "@no-redirect")
	}
	d.Requests = append(d.Requests, r)
}

func (d *document) insomniaBody(r *request, body object) {
	switch mime := body.str("mimeType"); mime {
	case "application/x-www-form-urlencoded":
		r.setForm(d.insomniaPairs(body.objects("params")))
	case "multipart/form-data":
		var parts []formPart
		for _, p := range enabled(body.objects("params")) {
			part := formPart{Name: p.str("name"), Value: d.insomniaText(p.str("value"))}
			if p.str("type") == "file" {
				part.File = p.str("fileName")
			}
			parts = append(parts, part)
		}
		r.setMultipart(parts)
	case "application/graphql":
		payload, err := decode([]byte(body.str("text")))
		if err != nil {
			d.warn("%q has a GraphQL body that could not be read.", r.Name)
			return
		}
		r.setGraphQL(d.insomniaText(payload.str("query")), d.insomniaText(payload.str("variables")))
	default:
		r.Body = d.insomniaText(body.str("text"))
		if file := body.str("fileName"); file != "" {
			r.Body = "< " + file
		}
		if mime != "" && r.Body != "" {
			r.defaultHeader("Content-Type", mime)
		}
	}
}

func (d *document) insomniaAuth(auth object, where string) []string {
	return d.authFrom(auth.str("type"), where, func(names ...string) string { return d.insomniaText(auth.str(names...)) })
}

// insomniaScripts adapts scripts: the insomnia object matches Postman's pm.
func insomniaScripts(item object) (pre, post []string) {
	scripts := item.obj("scripts")
	convert := func(code string) []string {
		if strings.TrimSpace(code) == "" {
			return nil
		}
		return []string{regexp.MustCompile(`\binsomnia\.`).ReplaceAllString(code, "pm.")}
	}
	return convert(item.str("preRequestScript") + scripts.str("preRequest")), convert(item.str("afterResponseScript") + scripts.str("afterResponse"))
}
