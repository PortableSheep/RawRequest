package importers

import (
	"errors"
	"strconv"
	"strings"
)

// parseBrunoYAML reads an OpenCollection file. Its documentation covers
// request files; collection, folder and environment files are read by the
// same field names, also when nested under "request".
func (d *document) parseBrunoYAML(data []byte) (brunoFile, error) {
	file := brunoFile{}
	root, err := decode(data)
	if err != nil {
		return file, err
	}
	info := root.obj("info")
	file.Name, file.Kind = info.str("name"), info.str("type")
	file.Seq, _ = strconv.ParseFloat(info.str("seq"), 64)
	if docs := text(root["docs"]); docs != "" {
		file.Comments = append(file.Comments, docs)
	}

	source, method := root.obj("http"), ""
	switch {
	case source != nil:
		method = source.str("method")
	case root.obj("graphql") != nil:
		source, method = root.obj("graphql"), "GRAPHQL"
	case root.obj("websocket") != nil:
		source, method = root.obj("websocket"), "WEBSOCKET"
	case root.obj("grpc") != nil:
		source = root.obj("grpc")
		method = "GRPC"
	case root.obj("request") != nil: // folder and collection defaults
		source = root.obj("request")
	case root["opencollection"] != nil || file.Kind == "folder":
		source = root
	default:
		return file, errors.New("it is not a Bruno request")
	}
	if root["opencollection"] == nil && file.Kind != "folder" && source.str("url") == "" {
		return file, errors.New("it has no URL")
	}

	file.Method, file.URL = method, source.str("url")
	if method == "GRPC" {
		file.URL = strings.TrimSuffix(file.URL, "/") + "/" + strings.TrimPrefix(source.str("method"), "/")
	}
	for _, h := range enabled(source.objects("headers")) {
		file.Headers = append(file.Headers, pair{h.str("name"), text(h["value"])})
	}
	var query []pair
	pathValues := map[string]string{}
	for _, p := range enabled(source.objects("params")) {
		if p.str("type") == "path" {
			pathValues[p.str("name")] = text(p["value"])
		} else {
			query = append(query, pair{p.str("name"), text(p["value"])})
		}
	}
	file.setPathParams(pathValues)
	file.addQuery(query)
	d.yamlBody(&file.request, source)

	file.InheritAuth = source.str("auth") == "inherit"
	if auth := source.obj("auth"); auth != nil {
		kind := auth.str("type")
		fields := auth
		if nested := auth.obj(kind); nested != nil {
			fields = nested
		}
		file.Auth = d.authFrom(kind, file.Name, fields.str)
	}

	runtime := root.obj("runtime")
	if runtime == nil {
		runtime = source
	}
	for _, s := range runtime.objects("scripts") {
		if s.str("type") == "before-request" {
			file.Pre = append(file.Pre, s.str("code"))
		} else {
			file.Post = append(file.Post, s.str("code"))
		}
	}
	for _, a := range enabled(runtime.objects("assertions")) {
		file.Post = append(file.Post, d.assertionScript(a.str("expression"), a.str("operator"), text(a["value"])))
	}
	for _, v := range enabled(runtime.objects("variables")) {
		file.Vars = append(file.Vars, pair{v.str("name"), text(v["value"])})
	}
	settings := root.obj("settings")
	if ms, err := strconv.Atoi(settings.str("timeout")); err == nil && ms > 0 {
		file.Directives = append(file.Directives, "@timeout "+strconv.Itoa(ms))
	}
	if follow, set := settings["followRedirects"].(bool); set && !follow {
		file.Directives = append(file.Directives, "@no-redirect")
	}
	return file, nil
}

func enabled(items []object) []object {
	var out []object
	for _, item := range items {
		if !item.flag("disabled") {
			out = append(out, item)
		}
	}
	return out
}

func (d *document) yamlBody(r *request, source object) {
	body := source.obj("body")
	if body == nil {
		return
	}
	switch kind := body.str("type"); kind {
	case "form-urlencoded":
		var fields []pair
		for _, f := range enabled(body.objects("data")) {
			fields = append(fields, pair{f.str("name"), text(f["value"])})
		}
		r.setForm(fields)
	case "multipart-form":
		var parts []formPart
		for _, f := range enabled(body.objects("data")) {
			if f.str("type") != "file" {
				parts = append(parts, formPart{Name: f.str("name"), Value: text(f["value"]), ContentType: f.str("contentType")})
				continue
			}
			files := f.list("value")
			if files == nil {
				files = []any{f["value"]}
			}
			for _, path := range files {
				parts = append(parts, formPart{Name: f.str("name"), File: text(path), ContentType: f.str("contentType")})
			}
		}
		r.setMultipart(parts)
	case "file":
		path := body.str("data", "filePath")
		if files := body.objects("data"); len(files) > 0 {
			path = files[0].str("filePath", "path")
		}
		r.Body = "< " + path
	case "graphql", "":
		content := body
		if data := body.obj("data"); data != nil {
			content = data
		}
		if query := content.str("query"); query != "" {
			r.setGraphQL(query, content.str("variables"))
		}
	default:
		r.Body = text(body["data"])
		r.defaultBodyType(kind)
	}
}

func (d *document) yamlEnvironment(env *environment, data []byte) error {
	root, err := decode(data)
	if err != nil {
		return err
	}
	if name := root.str("name"); name != "" {
		env.Name = name
	}
	variables := root.objects("variables")
	if len(variables) == 0 {
		return errors.New("no variables found")
	}
	for _, v := range enabled(variables) {
		if v.flag("secret") {
			d.addSecret(env, v.str("name"))
			continue
		}
		env.Vars = append(env.Vars, pair{v.str("name"), text(v["value"])})
	}
	return nil
}
