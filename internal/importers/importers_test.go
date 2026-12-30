package importers_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rawrequest/internal/cli"
	"rawrequest/internal/importers"
)

// importFiles writes files into a folder, imports paths from it (or the
// folder itself) and parses the outcome the way the app will.
func importFiles(t *testing.T, files map[string]string, paths ...string) (*importers.ImportResult, *cli.ParsedHttpFile) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "My API")
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	full := []string{dir}
	if len(paths) > 0 {
		full = nil
		for _, p := range paths {
			full = append(full, filepath.Join(dir, p))
		}
	}
	result, err := importers.ImportPaths(full)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 {
		t.Fatalf("got %d files", len(result.Files))
	}
	return result, cli.ParseHttpFile(result.Files[0].Content)
}

func find(t *testing.T, file *cli.ParsedHttpFile, name string) cli.Request {
	t.Helper()
	for _, r := range file.Requests {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("request %q is missing", name)
	return cli.Request{}
}

func check(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %q, want %q", what, got, want)
	}
}

func hasWarning(result *importers.ImportResult, part string) bool {
	return strings.Contains(strings.Join(result.Warnings, "\n"), part)
}

const postman = `{
 "info": {"name": "Shop: v2", "schema": "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
 "variable": [{"key": "baseUrl", "value": "https://api.test"}, {"key": "old", "value": "x", "disabled": true}],
 "auth": {"type": "bearer", "bearer": [{"key": "token", "value": "{{token}}", "type": "string"}]},
 "event": [{"listen": "prerequest", "script": {"exec": ["pm.variables.set('all', '1');"]}}],
 "item": [
  {"name": "Users", "auth": {"type": "basic", "basic": [{"key": "password", "value": "p w"}, {"key": "username", "value": "ada"}]}, "item": [
   {"name": "Get", "request": {"method": "GET", "description": "Reads one.\n@name nope",
     "header": [{"key": "Accept", "value": "application/json"}, {"key": "X-Off", "value": "1", "disabled": true}],
     "url": {"raw": "{{baseUrl}}/users/:id/:tab?q=a b", "variable": [{"key": "id", "value": "7"}, {"key": "tab", "value": ""}]}},
     "event": [{"listen": "test", "script": {"exec": ["pm.test('ok', () => {", "  pm.response.to.have.status(200);", "});"]}}],
     "response": [{"name": "saved"}]},
   {"name": "Get", "request": {"method": "DELETE", "auth": {"type": "noauth"}, "url": {"protocol": "https", "host": ["h", "test"], "path": ["a", "b"], "query": [{"key": "x", "value": "1 2"}, {"key": "y", "value": "2", "disabled": true}]}}}
  ]},
  {"name": "Json", "request": {"method": "POST", "url": "{{baseUrl}}/j", "body": {"mode": "raw", "raw": "{\"a\": 1}", "options": {"raw": {"language": "json"}}}}},
  {"name": "Form", "request": {"method": "POST", "url": "{{baseUrl}}/f", "body": {"mode": "urlencoded", "urlencoded": [{"key": "a", "value": "1&2"}, {"key": "b", "value": "{{v}}"}, {"key": "c", "value": "", "disabled": true}]}}},
  {"name": "Upload", "request": {"method": "POST", "url": "{{baseUrl}}/u", "header": [{"key": "Content-Type", "value": "multipart/form-data"}], "body": {"mode": "formdata", "formdata": [{"key": "note", "value": "hi", "type": "text"}, {"key": "file", "type": "file", "src": "/tmp/a.png"}]}}},
  {"name": "Graph", "request": {"method": "POST", "url": "{{baseUrl}}/g", "body": {"mode": "graphql", "graphql": {"query": "query { me }", "variables": "{\"x\": 1}"}}}},
  {"name": "OAuth", "request": {"method": "GET", "url": "{{baseUrl}}/o", "auth": {"type": "oauth2", "oauth2": [{"key": "grant_type", "value": "client_credentials"}, {"key": "accessTokenUrl", "value": "https://id.test/token"}, {"key": "clientId", "value": "c"}, {"key": "clientSecret", "value": "s"}, {"key": "scope", "value": "a b"}]}}},
  {"name": "Hawk", "request": {"method": "GET", "url": "{{baseUrl}}/h", "auth": {"type": "hawk", "hawk": []}}}
 ]}`

func TestPostmanCollection(t *testing.T) {
	result, file := importFiles(t, map[string]string{"c.json": postman}, "c.json")
	check(t, "file name", result.Files[0].Name, "Shop- v2.http")
	if len(file.Requests) != 8 {
		t.Fatalf("parsed %d requests", len(file.Requests))
	}
	check(t, "variable", file.Variables["baseUrl"], "https://api.test")
	if _, kept := file.Variables["old"]; kept {
		t.Error("disabled variable was kept")
	}

	get := find(t, file, "Get")
	check(t, "url", get.URL, "{{baseUrl}}/users/7/{{tab}}?q=a%20b")
	check(t, "group", get.Group, "Users")
	check(t, "folder auth", strings.Join(get.Options.Auth, "|"), "basic|ada|p w")
	check(t, "headers", get.Headers["Accept"]+get.Headers["X-Off"], "application/json")
	if !strings.Contains(get.PreScript, "'all'") || !strings.Contains(get.PostScript, "have.status(200)") {
		t.Errorf("scripts: %q, %q", get.PreScript, get.PostScript)
	}
	second := find(t, file, "Get 2")
	check(t, "assembled url", second.URL, "https://h.test/a/b?x=1%202")
	check(t, "no auth", strings.Join(second.Options.Auth, ""), "")

	body := find(t, file, "Json")
	check(t, "json", body.Body, `{"a": 1}`)
	check(t, "json type", body.Headers["Content-Type"], "application/json")
	check(t, "collection auth", strings.Join(body.Options.Auth, "|"), "bearer|{{token}}")
	check(t, "form", find(t, file, "Form").Body, "a=1%262&b={{v}}")
	upload := find(t, file, "Upload")
	if !strings.Contains(upload.Headers["Content-Type"], "boundary=") || !strings.Contains(upload.Body, `filename="a.png"`) || !strings.Contains(upload.Body, "\n< /tmp/a.png\n") || !strings.Contains(upload.Body, "\nhi\n") {
		t.Errorf("multipart: %+v", upload)
	}
	graph := find(t, file, "Graph")
	check(t, "graphql", graph.Method+" "+graph.Body, "GRAPHQL query { me }\n\n{\"x\": 1}")
	check(t, "oauth", strings.Join(find(t, file, "OAuth").Options.Auth, "|"), "oauth2|grant=client_credentials|token_url=https://id.test/token|client_id=c|client_secret=s|scope=a b")

	for _, part := range []string{"hawk auth", "example responses", `"Get" has its credentials`, `"OAuth" has its credentials`} {
		if !hasWarning(result, part) {
			t.Errorf("no warning about %s in %q", part, result.Warnings)
		}
	}
	if hasWarning(result, `"Json" has its credentials`) {
		t.Error("a {{variable}} is not a plain-text credential")
	}
}

func TestPostmanEnvironments(t *testing.T) {
	files := map[string]string{
		"c.json":       `{"info": {"name": "C"}, "item": [{"name": "A", "request": "https://a.test"}]}`,
		"dev.json":     `{"name": "Dev EU", "values": [{"key": "host", "value": "d", "enabled": true}, {"key": "off", "value": "x", "enabled": false}, {"key": "pw", "value": "hunter2", "type": "secret", "enabled": true}]}`,
		"globals.json": `{"name": "Globals", "_postman_variable_scope": "globals", "values": [{"key": "g", "value": "1"}]}`,
	}
	result, file := importFiles(t, files, "dev.json", "c.json", "globals.json")
	check(t, "short request", find(t, file, "A").URL, "https://a.test")
	env := file.Environments["Dev-EU"]
	check(t, "env", env["host"]+env["off"], "d")
	check(t, "secret", env["pw"], "{{secret:pw}}")
	check(t, "global", file.Variables["g"], "1")
	if strings.Contains(result.Files[0].Content, "hunter2") || !hasWarning(result, `secret "pw"`) {
		t.Errorf("secret handling: %q", result.Warnings)
	}
	_, alone := importFiles(t, files, "dev.json")
	check(t, "environment alone", alone.Environments["Dev-EU"]["host"], "d")
}

func TestBrunoCollection(t *testing.T) {
	result, file := importFiles(t, map[string]string{
		"bruno.json":           `{"name": "x"}`,
		"collection.bru":       "headers {\n  X-All: 1\n}\n\nauth {\n  mode: bearer\n}\n\nauth:bearer {\n  token: {{token}}\n}\n\nvars:pre-request {\n  shared: s\n}\n",
		"z.bru":                "meta {\n  name: First\n  type: http\n  seq: 1\n}\n\nget {\n  url: {{host}}/a/:id?q=1\n  body: none\n  auth: inherit\n}\n\nparams:query {\n  q: 1\n  ~off: 2\n  extra: a b\n}\n\nparams:path {\n  id: 9\n}\n\nheaders {\n  Accept: application/json\n  ~X-Off: 1\n}\n\nassert {\n  res.status: eq 200\n  res.body.name: contains ad\n}\n\nvars:post-response {\n  token2: res.body.token\n}\n",
		"a.bru":                "meta {\n  name: Second\n  type: http\n  seq: 2\n}\n\npost {\n  url: {{host}}/b\n  body: json\n  auth: none\n}\n\nbody:json {\n  {\n    \"brace\": \"}\"\n  }\n}\n\nbody:text {\n  unused\n}\n\nscript:pre-request {\n  const a = { b: 1 };\n  bru.setVar(\"n\", a.b);\n}\n\ntests {\n  test(\"ok\", function() {\n    expect(res.status).to.equal(200);\n  });\n}\n",
		"sub/folder.bru":       "meta {\n  name: Sub\n}\n\nheaders {\n  X-Sub: 2\n}\n\nvars:pre-request {\n  v: {{shared}}-1\n}\n",
		"sub/up.bru":           "meta {\n  name: Up\n  type: http\n}\n\npost {\n  url: {{host}}/up\n  body: multipartForm\n  auth: basic\n}\n\nauth:basic {\n  username: u\n  password: {{pw}}\n}\n\nbody:multipart-form {\n  note: hi\n  f: @file(./x.pdf) @contentType(application/pdf)\n}\n",
		"sub/bad.bru":          "meta {\n  name: Bad\n  type: http\n}\n",
		"environments/dev.bru": "vars {\n  host: https://dev.test\n  ~off: 1\n}\nvars:secret [\n  pw,\n  token\n]\n",
	})
	if len(file.Requests) != 3 {
		t.Fatalf("parsed %d requests: %s", len(file.Requests), result.Files[0].Content)
	}
	if file.Requests[0].Name != "First" || file.Requests[1].Name != "Second" {
		t.Error("requests should follow seq, not the file name")
	}
	one := file.Requests[0]
	check(t, "url", one.URL, "{{host}}/a/9?q=1&extra=a%20b")
	check(t, "inherited auth", strings.Join(one.Options.Auth, "|"), "bearer|{{token}}")
	check(t, "headers", one.Headers["X-All"]+one.Headers["Accept"]+one.Headers["X-Off"], "1application/json")
	for _, part := range []string{`expect(res.status).to.equal(200)`, `expect(res.body.name).to.include("ad")`, `setVar("token2", res.body.token)`} {
		if !strings.Contains(one.PostScript, part) {
			t.Errorf("post script lacks %s: %s", part, one.PostScript)
		}
	}
	two := file.Requests[1]
	check(t, "body", two.Body, "{\n  \"brace\": \"}\"\n}")
	check(t, "auth none", strings.Join(two.Options.Auth, ""), "")
	if !strings.Contains(two.PreScript, `bru.setVar("n", a.b)`) || !strings.Contains(two.PostScript, "to.equal(200)") {
		t.Errorf("scripts: %q %q", two.PreScript, two.PostScript)
	}
	up := find(t, file, "Up")
	check(t, "folder", up.Group+up.Headers["X-Sub"], "sub2")
	check(t, "own auth", strings.Join(up.Options.Auth, "|"), "basic|u|{{pw}}")
	if !strings.Contains(up.PreScript, `setVar("v", bru.interpolate("{{shared}}-1"))`) || !strings.Contains(up.Body, "Content-Type: application/pdf\n\n< ./x.pdf") {
		t.Errorf("up: %+v", up)
	}
	check(t, "collection variable", file.Variables["shared"], "s")
	check(t, "environment", file.Environments["dev"]["host"]+file.Environments["dev"]["pw"]+file.Environments["dev"]["off"], "https://dev.test{{secret:pw}}")
	if !hasWarning(result, "sub/bad.bru was skipped") {
		t.Errorf("warnings: %q", result.Warnings)
	}
}

func TestBrunoYAML(t *testing.T) {
	_, file := importFiles(t, map[string]string{
		"opencollection.yml":   "opencollection: 1.0.0\ninfo:\n  name: Shop\nrequest:\n  headers:\n    - {name: X-All, value: '1'}\n  auth: {type: bearer, token: '{{t}}'}\n",
		"a.yml":                "info: {name: Create, type: http, seq: 2}\nhttp:\n  method: POST\n  url: https://x.test/:id\n  params:\n    - {name: id, value: 5, type: path}\n    - {name: q, value: '1', type: query}\n    - {name: off, value: '1', type: query, disabled: true}\n  body:\n    type: json\n    data: |-\n      {\"a\": 1}\n  auth: inherit\nruntime:\n  scripts:\n    - {type: before-request, code: 'let a = 1;'}\n    - {type: tests, code: 'test(\"t\", () => {});'}\n  assertions:\n    - {expression: res.status, operator: eq, value: '201'}\nsettings: {timeout: 500, followRedirects: false}\n",
		"b.yml":                "info: {name: Form, type: http, seq: 1}\nhttp:\n  method: POST\n  url: https://x.test\n  body:\n    type: form-urlencoded\n    data:\n      - {name: a, value: b}\n",
		"environments/dev.yml": "name: dev\nvariables:\n  - {name: host, value: h}\n  - {name: key, secret: true}\n",
	})
	check(t, "order", file.Requests[0].Name, "Form")
	check(t, "form", file.Requests[0].Body, "a=b")
	create := find(t, file, "Create")
	check(t, "url", create.URL, "https://x.test/5?q=1")
	check(t, "inherited", strings.Join(create.Options.Auth, "|")+create.Headers["X-All"], "bearer|{{t}}1")
	check(t, "body", create.Body, `{"a": 1}`)
	if create.Options.Timeout != 500 || !create.Options.NoRedirect || !strings.Contains(create.PreScript, "let a = 1;") || !strings.Contains(create.PostScript, "to.equal(201)") {
		t.Errorf("create: %+v", create)
	}
	check(t, "env", file.Environments["dev"]["host"]+file.Environments["dev"]["key"], "h{{secret:key}}")
}

func TestInsomniaV4(t *testing.T) {
	result, file := importFiles(t, map[string]string{"i.json": `{"_type": "export", "__export_format": 4, "resources": [
	 {"_id": "wrk_1", "_type": "workspace", "name": "Shop"},
	 {"_id": "env_0", "_type": "environment", "parentId": "wrk_1", "name": "Base", "data": {"api": {"host": "https://a.test"}, "n": 3}},
	 {"_id": "env_1", "_type": "environment", "parentId": "env_0", "name": "Prod", "data": {"api": {"host": "https://p.test"}}},
	 {"_id": "fld_1", "_type": "request_group", "parentId": "wrk_1", "name": "Users"},
	 {"_id": "req_2", "_type": "request", "parentId": "fld_1", "metaSortKey": -1, "name": "Two", "method": "POST", "url": "{{ _.api.host }}/two", "body": {"mimeType": "application/json", "text": "{\"id\": \"{% uuid 'v4' %}\"}"}, "authentication": {"type": "bearer", "token": "{{ _.t }}"}},
	 {"_id": "req_1", "_type": "request", "parentId": "fld_1", "metaSortKey": -5, "name": "One", "method": "GET", "url": "{{ _.api.host }}/one", "parameters": [{"name": "q", "value": "x y"}, {"name": "o", "value": "1", "disabled": true}], "headers": [{"name": "A", "value": "{% response 'body', 'x' %}"}]}
	]}`}, "i.json")
	check(t, "order", file.Requests[0].Name, "One")
	check(t, "url", file.Requests[0].URL, "{{api.host}}/one?q=x%20y")
	check(t, "body", file.Requests[1].Body, `{"id": "{{$uuid}}"}`)
	check(t, "auth", strings.Join(file.Requests[1].Options.Auth, "|"), "bearer|{{t}}")
	check(t, "vars", file.Variables["api.host"]+file.Variables["n"]+file.Environments["Prod"]["api.host"], "https://a.test3https://p.test")
	check(t, "group", file.Requests[1].Group, "Users")
	if !hasWarning(result, "{% response") {
		t.Errorf("warnings: %q", result.Warnings)
	}
}

func TestInsomniaV5(t *testing.T) {
	_, file := importFiles(t, map[string]string{"i.yaml": `type: collection.insomnia.rest/5.0
name: Shop
collection:
  - name: Users
    headers: [{name: X-F, value: "1"}]
    children:
      - url: "{{ _.host }}/graph"
        name: Graph
        method: POST
        body: {mimeType: application/graphql, text: '{"query":"{ me }","variables":{"a":1}}'}
        scripts: {preRequest: "insomnia.environment.set('a', 1);"}
        settings: {followRedirects: "off"}
environments:
  name: Base
  data: {host: https://a.test}
  subEnvironments: [{name: Prod, data: {host: https://p.test}}]
`}, "i.yaml")
	graph := find(t, file, "Graph")
	check(t, "method", graph.Method, "GRAPHQL")
	if !strings.HasPrefix(graph.Body, "{ me }\n\n{") || !strings.Contains(graph.PreScript, "pm.environment.set") || !graph.Options.NoRedirect {
		t.Errorf("graph: %+v", graph)
	}
	check(t, "scope", graph.Group+graph.Headers["X-F"]+file.Environments["Prod"]["host"], "Users1https://p.test")
}

func TestOpenAPI3(t *testing.T) {
	result, file := importFiles(t, map[string]string{"o.yaml": `openapi: 3.0.3
info: {title: Pets}
servers: [{url: "https://{r}.pets.test/v1/", variables: {r: {default: eu}}}, {url: https://stage.pets.test, description: Staging}]
security: [{bearer: []}]
paths:
  /pets/{petId}:
    parameters: [{$ref: '#/components/parameters/PetId'}]
    get:
      operationId: getPet
      tags: [pets]
      parameters:
        - {name: verbose, in: query, required: true, schema: {type: boolean}}
        - {name: page, in: query, schema: {type: integer}}
      responses: {200: {content: {application/json: {}}}}
  /pets:
    post:
      summary: Create a pet
      security: [{key: []}]
      requestBody: {content: {application/json: {schema: {$ref: '#/components/schemas/Pet'}}}}
  /open:
    get: {security: []}
components:
  parameters: {PetId: {name: petId, in: path, required: true, schema: {type: integer, example: 42}}}
  securitySchemes: {bearer: {type: http, scheme: bearer}, key: {type: apiKey, in: query, name: api_key}}
  schemas:
    Pet:
      allOf: [{type: object, properties: {name: {type: string, example: Rex}}}]
      properties:
        id: {type: integer, readOnly: true}
        born: {type: string, format: date}
        parent: {$ref: '#/components/schemas/Pet'}
`}, "o.yaml")
	check(t, "base", file.Variables["baseUrl"]+file.Environments["Staging"]["baseUrl"], "https://eu.pets.test/v1https://stage.pets.test")
	get := find(t, file, "getPet")
	check(t, "url", get.URL, "{{baseUrl}}/pets/{{petId}}?verbose=true")
	check(t, "path example", file.Variables["petId"], "42")
	check(t, "auth", strings.Join(get.Options.Auth, "|")+get.Group+get.Headers["Accept"], "bearer|{{token}}petsapplication/json")
	create := find(t, file, "Create a pet")
	check(t, "own auth", strings.Join(create.Options.Auth, "|"), "apikey|api_key|{{apiKey}}|query")
	if !strings.Contains(create.Body, `"name": "Rex"`) || !strings.Contains(create.Body, `"born": "2025-01-31"`) || strings.Contains(create.Body, `"id"`) {
		t.Errorf("body: %s", create.Body)
	}
	if auth := find(t, file, "GET /open").Options.Auth; len(auth) != 0 {
		t.Errorf("open endpoint has auth %v", auth)
	}
	if !strings.Contains(result.Files[0].Content, "Optional query parameters: page=1") || !hasWarning(result, "need credentials") {
		t.Errorf("notes missing: %q", result.Warnings)
	}
}

func TestSwagger2(t *testing.T) {
	_, file := importFiles(t, map[string]string{"s.json": `{"swagger": "2.0", "info": {"title": "Old"}, "host": "old.test", "basePath": "/api", "schemes": ["http"],
	 "paths": {"/a": {"post": {"summary": "A", "parameters": [{"in": "body", "name": "b", "schema": {"$ref": "#/definitions/B"}}]}},
	 "/f": {"post": {"summary": "F", "parameters": [{"in": "formData", "name": "x", "type": "string", "default": "d"}]}}},
	 "definitions": {"B": {"type": "object", "properties": {"n": {"type": "number"}}}}}`}, "s.json")
	check(t, "base", file.Variables["baseUrl"], "http://old.test/api")
	if body := find(t, file, "A").Body; !strings.Contains(body, `"n": 1.5`) {
		t.Errorf("body %s", body)
	}
	check(t, "form", find(t, file, "F").Body, "x=d")
}

func TestAwkwardContentStaysParseable(t *testing.T) {
	result, file := importFiles(t, map[string]string{"c.json": `{"info": {"name": "../../etc/x"}, "variable": [{"key": "my var", "value": "a\nb"}],
	 "item": [{"name": "a, b\nc", "request": {"method": "POST", "url": "https://x.test/a b", "header": [{"key": "Authorization", "value": "x"}, {"key": "X", "value": "1\nEvil: 2"}], "body": {"mode": "raw", "raw": "### title\ntext"}, "auth": {"type": "basic", "basic": {"username": "a \"b", "password": "c 'd"}}}}, {"name": "next", "request": {"method": "GET", "url": "https://x.test"}}]}`}, "c.json")
	if strings.ContainsAny(result.Files[0].Name, `/\`) || strings.HasPrefix(result.Files[0].Name, ".") {
		t.Errorf("unsafe file name %q", result.Files[0].Name)
	}
	if len(file.Requests) != 2 {
		t.Fatalf("parsed %d requests: %s", len(file.Requests), result.Files[0].Content)
	}
	r := file.Requests[0]
	check(t, "name", r.Name, "a b c")
	check(t, "url", r.URL, "https://x.test/a%20b")
	check(t, "body", r.Body, "\\### title\ntext")
	check(t, "header", r.Headers["X"], "1 Evil: 2")
	check(t, "auth", strings.Join(r.Options.Auth, "|"), `basic|a "b|c 'd`)
	check(t, "variable", file.Variables["my_var"], "a b")
}

func TestUnusableInputIsExplained(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for path, want := range map[string]string{
		filepath.Join(dir, "missing.json"):     "cannot access",
		write("bad.json", "{oops"):             "not valid",
		write("list.json", "[1]"):              "not valid",
		write("other.json", `{"hello": true}`): "unrecognized",
		dir:                                    "not a Bruno collection",
	} {
		if _, err := importers.ImportFromPath(path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", filepath.Base(path), err)
		}
	}
}

func TestOpenAPIServerOverridesAndCookieKey(t *testing.T) {
	result, file := importFiles(t, map[string]string{"o.yaml": `openapi: 3.0.3
info: {title: Servers}
servers: [{url: https://api.test/v1}]
security: [{session: []}]
paths:
  /root: {get: {summary: Root, parameters: [{name: lang, in: cookie, schema: {type: string, example: en}}]}}
  /files:
    servers: [{url: https://files.test/}]
    get: {summary: Path}
    post: {summary: Operation, servers: [{url: "https://{r}.up.test", variables: {r: {default: eu}}}]}
    put: {summary: Relative, servers: [{url: /v2}]}
    delete: {summary: Same, servers: [{url: https://api.test/v1/}]}
components:
  securitySchemes: {session: {type: apiKey, in: cookie, name: sid}}
`}, "o.yaml")
	expand := func(name string) string {
		url := find(t, file, name).URL
		for key, value := range file.Variables {
			url = strings.ReplaceAll(url, "{{"+key+"}}", value)
		}
		return url
	}
	for name, want := range map[string]string{
		"Root": "https://api.test/v1/root", "Path": "https://files.test/files", "Operation": "https://eu.up.test/files",
		"Relative": "https://api.test/v2/files", "Same": "https://api.test/v1/files",
	} {
		check(t, name, expand(name), want)
	}
	root := find(t, file, "Root")
	check(t, "cookie", root.Headers["Cookie"], "lang=en; sid={{apiKey}}")
	if len(root.Options.Auth) != 0 || !hasWarning(result, "as a cookie") {
		t.Errorf("auth %v, warnings %q", root.Options.Auth, result.Warnings)
	}
}
