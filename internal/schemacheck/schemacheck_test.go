package schemacheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"rawrequest/internal/importers"
)

const base = "https://api.petstore.test/v1"

func petstore(t testing.TB) *Spec {
	t.Helper()
	spec, err := Load("testdata/petstore.yaml", nil)
	if err != nil {
		t.Fatal(err)
	}
	return spec
}

func inline(t testing.TB, document string) *Spec {
	t.Helper()
	spec, err := Load("inline.yaml", func(string) ([]byte, error) { return []byte(document), nil })
	if err != nil {
		t.Fatal(err)
	}
	return spec
}

func lines(problems []Problem) string {
	out := make([]string, len(problems))
	for i, p := range problems {
		out[i] = p.String()
	}
	return strings.Join(out, "\n")
}

func expect(t *testing.T, name string, got []Problem, want ...string) {
	t.Helper()
	if text := lines(got); text != strings.Join(want, "\n") {
		t.Errorf("%s:\n got: %s\nwant: %s", name, strings.ReplaceAll(text, "\n", "\n      "), strings.Join(want, "\n      "))
	}
}

const goodPet = `{"id": 7, "name": "Rex", "price": 12.5, "tags": ["a"], "born": "2024-02-29", "owner": {"name": "Ann", "email": "ann@example.com"}, "status": "sold"}`

func TestValidBodiesPass(t *testing.T) {
	spec := petstore(t)
	for _, c := range []struct {
		method, url string
		status      int
		contentType string
		body        string
	}{
		{"GET", base + "/pets/7", 200, "application/json", goodPet},
		{"get", base + "/pets/7", 200, "Application/JSON; charset=utf-8", `{"id": 7, "name": "Rex"}`},
		{"GET", base + "/pets/7", 200, "application/json", `{"id": 9007199254740993123, "name": "Rex", "unknown": {"kept": true}}`},
		{"GET", base + "/pets", 200, "application/json", `{"items": [` + goodPet + `, {"id": 1, "name": "a", "parent": {"id": 2, "name": "b"}}]}`},
		{"GET", base + "/pets", 200, "application/json", `{"items": []}`},
		{"POST", base + "/pets", 201, "application/json", goodPet},
		{"GET", base + "/pets/mine", 200, "application/json", `{"mine": false}`},
		{"GET", base + "/owners/o-1/pets/7", 200, "application/json", `{"id": 7, "name": "Rex", "breed": "collie"}`},
		{"GET", base + "/reports/2026-12.json", 200, "application/json", `{"total": 3}`},
		{"GET", base + "/shapes", 200, "application/json", `[{"kind": "circle", "radius": 1.5}, {"kind": "square", "side": 2}]`},
		{"GET", base + "/ids", 200, "application/json", `12`},
		{"GET", base + "/ids", 200, "application/json", `"00000000-0000-4000-8000-000000000000"`},
		{"DELETE", base + "/pets/7", 204, "", ``},
		{"GET", base + "/ping", 200, "application/json", `{"ok": true}`},
	} {
		expect(t, c.method+" "+c.url+" "+c.body, spec.Validate(c.method, c.url, c.status, c.contentType, []byte(c.body)))
	}
}

func TestInvalidBodiesAreExplained(t *testing.T) {
	spec := petstore(t)
	get := func(path, body string) []Problem {
		return spec.Validate("GET", base+path, 200, "application/json", []byte(body))
	}
	expect(t, "types, formats and limits",
		get("/pets/7", `{"id": "7", "name": "", "price": "1", "tags": [1, "a"], "status": "lost", "born": "yesterday"}`),
		`/born: "yesterday" is not a valid date`,
		`/id: expected integer, got string`,
		`/name: shorter than 1 characters (has 0)`,
		`/price: expected number, got string`,
		`/status: expected one of "available", "sold", null, got "lost"`,
		`/tags/0: expected string, got number`)
	expect(t, "nested item", get("/pets", `{"items": [{"id": 1, "name": "a"}, {"id": 2, "name": "b", "price": "9"}]}`),
		`/items/1/price: expected number, got string`)
	expect(t, "required at the top", get("/pets/7", `{"id": 7}`), `body: missing required property "name"`)
	expect(t, "several required", get("/pets/7", `{}`), `body: missing required properties "id", "name"`)
	expect(t, "wrong top type", get("/pets/7", `[]`), `body: expected object, got array`)
	expect(t, "float for integer", get("/pets/7", `{"id": 7.5, "name": "x"}`), `/id: expected integer, got number`)
	expect(t, "additionalProperties", get("/pets/mine", `{"mine": true, "more": 2, "extra": 1}`), `body: unexpected properties "extra", "more"`)
	expect(t, "exclusiveMinimum as 3.0 writes it", get("/reports/2026-12.json", `{"total": 0}`), `/total: expected more than 0, got 0`)
	expect(t, "pointer escaping", get("/pets/mine", `{"mine": true, "a/b": 1}`), `body: unexpected property "a/b"`)

	pets := `{"items": [` + strings.Repeat(`{"id": "x", "name": 1},`, 30) + `{"id": 1, "name": "ok"}]}`
	many := get("/pets", pets)
	if len(many) != maxProblems+1 || many[maxProblems].String() != "body: and 35 more problems" {
		t.Errorf("got %d problems, the last is %q", len(many), many[len(many)-1])
	}
}

func TestProblemFields(t *testing.T) {
	got := petstore(t).Validate("GET", base+"/pets", 200, "application/json", []byte(`{"items": [{"id": 1, "name": 5}]}`))
	want := []Problem{{Kind: KindBody, Path: "/items/0/name", Message: "expected string, got number"}}
	if len(got) != 1 || got[0] != want[0] {
		t.Errorf("got %+v, want %+v", got, want)
	}
	data, _ := json.Marshal(got[0])
	if string(data) != `{"kind":"body","path":"/items/0/name","message":"expected string, got number"}` {
		t.Errorf("json: %s", data)
	}
}

func TestNullable(t *testing.T) {
	spec := petstore(t)
	pet := func(body string) []Problem {
		return spec.Validate("GET", base+"/pets/7", 200, "application/json", []byte(body))
	}
	expect(t, "null where nullable", pet(`{"id": 1, "name": "a", "tag": null, "status": null, "owner": null}`))
	expect(t, "null where not nullable", pet(`{"id": 1, "name": null, "price": null}`),
		`/name: expected string, got null`, `/price: expected number, got null`)
	expect(t, "nullable still checks the type", pet(`{"id": 1, "name": "a", "tag": 5}`), `/tag: expected string or null, got number`)
	expect(t, "nullable reference still checks the object", pet(`{"id": 1, "name": "a", "owner": {"nam": "x", "email": "nope"}}`),
		`/owner: missing required property "name"`, `/owner: unexpected property "nam"`, `/owner/email: "nope" is not a valid email`)
	expect(t, "nullable reference with another type", pet(`{"id": 1, "name": "a", "owner": 3}`), `/owner: expected object or null, got number`)
	expect(t, "nullable property of the response schema", spec.Validate("GET", base+"/pets", 200, "application/json", []byte(`{"items": [], "next": null}`)))
	expect(t, "and its type", spec.Validate("GET", base+"/pets", 200, "application/json", []byte(`{"items": [], "next": 4}`)), `/next: expected string or null, got number`)
}

func TestReferencesAndComposition(t *testing.T) {
	spec := petstore(t)
	expect(t, "allOf: both parts apply",
		spec.Validate("GET", base+"/owners/o-1/pets/7", 200, "application/json", []byte(`{"id": "7", "breed": 3}`)),
		`body: missing required property "name"`, `/breed: expected string, got number`, `/id: expected integer, got string`)
	expect(t, "recursive reference",
		spec.Validate("GET", base+"/pets/7", 200, "application/json", []byte(`{"id": 1, "name": "a", "parent": {"id": 2, "name": "b", "parent": {"id": "3", "name": "c"}}}`)),
		`/parent/parent/id: expected integer, got string`)
	expect(t, "oneOf",
		spec.Validate("GET", base+"/shapes", 200, "application/json", []byte(`[{"kind": "circle", "radius": 1}, {"kind": "square", "side": "2"}, {"kind": "blob"}, 3]`)),
		`/1: fits none of the 2 alternatives (closest: /1/side: expected number, got string)`,
		`/2: fits none of the 2 alternatives (closest: /2: missing required property "radius")`,
		`/3: expected object, got number`)
	expect(t, "anyOf, no alternative of that type", spec.Validate("GET", base+"/ids", 200, "application/json", []byte(`true`)), `body: expected integer or string, got boolean`)
	expect(t, "anyOf, one alternative of that type", spec.Validate("GET", base+"/ids", 200, "application/json", []byte(`"abc"`)), `body: "abc" is not a valid uuid`)
	expect(t, "response behind a reference",
		spec.Validate("GET", base+"/pets/7", 404, "application/json", []byte(`{"code": "x"}`)),
		`body: missing required property "message"`, `/code: expected integer, got string`)
	expect(t, "path item behind a reference", spec.Validate("GET", base+"/ping", 200, "application/json", []byte(`{"ok": 1}`)), `/ok: expected boolean, got number`)

	more := inline(t, `openapi: 3.0.0
paths:
  /a:
    get:
      responses:
        "200":
          content:
            application/json:
              schema:
                oneOf: [{type: number}, {type: integer}]
`)
	expect(t, "oneOf with two matches", more.Validate("GET", "/a", 200, "application/json", []byte(`1`)), `body: fits 2 of the alternatives, but must fit exactly one`)
}

func TestPathMatching(t *testing.T) {
	spec := petstore(t)
	pet := []byte(`{"id": 1}`) // invalid as a Pet and as a Dog, valid for nothing else
	for url, want := range map[string]string{
		"https://api.petstore.test/v1/pets/7":                  `body: missing required property "name"`,
		"http://localhost:3000/v1/pets/7?verbose=true&x=/pets": `body: missing required property "name"`,
		"HTTP://127.0.0.1/v1/pets/7#frag":                      `body: missing required property "name"`,
		"/v1/pets/7":                                           `body: missing required property "name"`,
		"https://api.petstore.test/v1/pets/7/":                 `body: missing required property "name"`,
		// The second server: its variables match any value.
		"https://us.petstore.test/api/v2/pets/7": `body: missing required property "name"`,
		// A server without the base path, such as a local one.
		"http://localhost:8080/pets/7": `body: missing required property "name"`,
		// Several parameters, and one holding an escaped slash.
		base + "/owners/o-1/pets/7":    `body: missing required property "breed"` + "\n" + `body: missing required property "name"`,
		base + "/owners/a%2Fb/pets/7":  `body: missing required property "breed"` + "\n" + `body: missing required property "name"`,
		base + "/owners/o%201/pets/7":  `body: missing required property "breed"` + "\n" + `body: missing required property "name"`,
		base + "/reports/2026-12.json": `body: missing required property "total"`,
		// A literal path wins over a template.
		base + "/pets/mine": `body: missing required property "mine"` + "\n" + `body: unexpected property "id"`,
		// The path's own server replaces the document's.
		"https://old.petstore.test/legacy-api/legacy": ``,
		// Not in the document.
		base + "/pets/7/photos":            `GET /v1/pets/7/photos is not in the OpenAPI document`,
		base + "/owners/o-1/pets":          `GET /v1/owners/o-1/pets is not in the OpenAPI document`,
		base + "/owners//pets/7":           `GET /v1/owners//pets/7 is not in the OpenAPI document`,
		base + "/reports/2026.json":        `GET /v1/reports/2026.json is not in the OpenAPI document`,
		"https://api.petstore.test/v2/pet": `GET /v2/pet is not in the OpenAPI document`,
		"https://api.petstore.test":        `GET / is not in the OpenAPI document`,
	} {
		got := spec.Validate("GET", url, 200, "application/json", pet)
		if text := lines(got); text != want {
			t.Errorf("%s:\n got: %s\nwant: %s", url, text, want)
		}
		if strings.Contains(want, "not in the OpenAPI document") && (len(got) != 1 || got[0].Kind != KindPath || got[0].Path != "") {
			t.Errorf("%s: %+v", url, got)
		}
	}
	got := spec.Validate("GET", "http://[::1", 200, "application/json", pet)
	if len(got) != 1 || got[0].Kind != KindRequest {
		t.Errorf("unreadable URL: %+v", got)
	}
	got = spec.Validate("PATCH", base+"/pets/7", 200, "application/json", pet)
	expect(t, "undocumented method", got, `PATCH is not documented for /pets/{petId} (documented: GET, DELETE)`)
	if got[0].Kind != KindMethod {
		t.Errorf("kind = %s", got[0].Kind)
	}
}

func TestStatusSelection(t *testing.T) {
	spec := petstore(t)
	broken := []byte(`{"code": "x", "message": "m"}`)
	errorBody := `/code: expected integer, got string`
	// Exact status first.
	expect(t, "exact", spec.Validate("GET", base+"/pets/7", 404, "application/json", broken), errorBody)
	expect(t, "exact wins over default", spec.Validate("GET", base+"/pets", 200, "application/json", broken), `body: missing required property "items"`)
	// Then the range.
	expect(t, "4XX for 422", spec.Validate("POST", base+"/pets", 422, "application/json", broken), errorBody)
	expect(t, "4XX for 400", spec.Validate("POST", base+"/pets", 400, "application/json", broken), errorBody)
	expect(t, "2XX for 202", spec.Validate("GET", base+"/ping", 202, "application/json", []byte(`{}`)), `body: missing required property "ok"`)
	// Then default.
	expect(t, "default for 500", spec.Validate("GET", base+"/pets", 500, "application/json", broken), errorBody)
	expect(t, "default for 404", spec.Validate("GET", base+"/pets", 404, "application/json", broken), errorBody)
	// Otherwise the status is undocumented.
	for name, got := range map[string][]Problem{
		"status 500 is not documented for POST /pets (documented: 201, 4XX)":                  spec.Validate("POST", base+"/pets", 500, "application/json", broken),
		"status 200 is not documented for DELETE /pets/{petId} (documented: 204)":             spec.Validate("DELETE", base+"/pets/7", 200, "", nil),
		"status 500 is not documented for GET /pets/{petId} (documented: 200, 404)":           spec.Validate("GET", base+"/pets/7", 500, "text/html", []byte("<h1>oops</h1>")),
		"status 302 is not documented for GET /ping (documented: 2XX)":                        spec.Validate("GET", base+"/ping", 302, "", nil),
		"status 201 is not documented for GET /pets/mine (documented: 200)":                   spec.Validate("GET", base+"/pets/mine", 201, "application/json", []byte(`{"mine": true}`)),
		"status 404 is not documented for GET /reports/{year}-{month}.json (documented: 200)": spec.Validate("GET", base+"/reports/2026-12.json", 404, "", nil),
	} {
		expect(t, name, got, name)
		if len(got) == 1 && got[0].Kind != KindStatus {
			t.Errorf("%s: kind = %s", name, got[0].Kind)
		}
	}

	lower := inline(t, "openapi: 3.1.0\npaths:\n  /a:\n    get:\n      responses:\n        5xx: {content: {application/json: {schema: {type: object}}}}\n")
	expect(t, "lower-case range", lower.Validate("GET", "/a", 503, "application/json", []byte(`[]`)), `body: expected object, got array`)
	none := inline(t, "openapi: 3.1.0\npaths:\n  /a:\n    get: {}\n")
	expect(t, "no responses", none.Validate("GET", "/a", 200, "", nil), `status 200 is not documented for GET /a (documented: none)`)
}

func TestContentTypes(t *testing.T) {
	spec := petstore(t)
	notAPet := []byte(`<pet/>`)
	// Bodies that are not JSON are not checked, whatever the document says.
	for _, contentType := range []string{"text/html", "application/xml", "text/plain; charset=utf-8", "application/octet-stream", "image/png", "garbage;;;"} {
		expect(t, contentType, spec.Validate("GET", base+"/pets/7", 200, contentType, notAPet))
	}
	expect(t, "documented CSV", spec.Validate("GET", base+"/export", 200, "text/csv", []byte("a,b\n1,2")))
	expect(t, "no content type, not JSON", spec.Validate("GET", base+"/pets/7", 200, "", []byte("plain words")))
	expect(t, "no content type, no body", spec.Validate("GET", base+"/pets/7", 200, "", nil))
	// JSON is checked.
	expect(t, "no content type, but JSON", spec.Validate("GET", base+"/pets/7", 200, "", []byte(` {"id": 1}`)), `body: missing required property "name"`)
	expect(t, "+json, documented", spec.Validate("GET", base+"/pets/7", 404, "application/problem+json", []byte(`{"code": 1}`)), `body: missing required property "message"`)
	expect(t, "media type range", spec.Validate("GET", base+"/ids", 200, "application/vnd.ids+json", []byte(`[]`)), `body: expected integer or string, got array`)
	expect(t, "documented key with a parameter", spec.Validate("POST", base+"/pets", 201, "application/json", []byte(`{"id": 1}`)), `body: missing required property "name"`)
	got := spec.Validate("GET", base+"/export", 200, "application/json", []byte(`{}`))
	expect(t, "JSON where only CSV is documented", got, `the content type application/json is not documented for GET /export with status 200 (documented: text/csv)`)
	if got[0].Kind != KindContentType {
		t.Errorf("kind = %s", got[0].Kind)
	}
	expect(t, "+json, not documented", spec.Validate("GET", base+"/pets/7", 200, "application/hal+json", []byte(`{}`)),
		`the content type application/hal+json is not documented for GET /pets/{petId} with status 200 (documented: application/json)`)
	// Nothing to check against.
	expect(t, "response without content", spec.Validate("DELETE", base+"/pets/7", 204, "application/json", []byte(`{"anything": 1}`)))
	expect(t, "media type without schema", spec.Validate("GET", "https://old.petstore.test/legacy-api/legacy", 200, "application/json", []byte(`not json`)))
	expect(t, "HEAD has no body", spec.Validate("HEAD", base+"/pets/7", 200, "application/json", nil), `HEAD is not documented for /pets/{petId} (documented: GET, DELETE)`)
	// Broken bodies.
	expect(t, "empty", spec.Validate("GET", base+"/pets/7", 200, "application/json", []byte("  \n")), `body: empty, but the document describes a JSON body`)
	expect(t, "empty 204", spec.Validate("GET", base+"/ping", 204, "application/json", nil))
	expect(t, "truncated", spec.Validate("GET", base+"/pets/7", 200, "application/json", []byte(`{"id": 1,`)), `body: not valid JSON: unexpected EOF`)
	expect(t, "trailing text", spec.Validate("GET", base+"/pets/7", 200, "application/json", []byte(`{"id": 1, "name": "a"} {}`)), `body: not valid JSON: there is text after the JSON value`)

	head := inline(t, "openapi: 3.1.0\npaths:\n  /a:\n    head:\n      responses:\n        200: {content: {application/json: {schema: {type: object}}}}\n")
	expect(t, "documented HEAD", head.Validate("HEAD", "/a", 200, "application/json", nil))
}

const spec31 = `{
  "openapi": "3.1.0",
  "info": {"title": "T", "version": "1"},
  "servers": [{"url": "/api"}],
  "paths": {
    "/things/{id}": {
      "get": {
        "responses": {
          "200": {
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "required": ["id"],
                  "properties": {
                    "id": {"type": ["string", "null"]},
                    "kind": {"const": "thing"},
                    "size": {"$ref": "#/components/schemas/Size", "description": "3.1 allows text next to a reference"},
                    "score": {"type": "number", "exclusiveMinimum": 0},
                    "old": {"type": "string", "nullable": true}
                  },
                  "unevaluatedProperties": false
                }
              }
            }
          }
        }
      }
    }
  },
  "components": {"schemas": {"Size": {"type": "integer", "maximum": 10}}}
}`

func TestOpenAPI31AndJSONDocuments(t *testing.T) {
	spec := inline(t, spec31)
	get := func(body string) []Problem {
		return spec.Validate("GET", "http://localhost/api/things/1", 200, "application/json", []byte(body))
	}
	expect(t, "valid", get(`{"id": null, "kind": "thing", "size": 10, "score": 0.5, "old": null}`))
	expect(t, "invalid", get(`{"id": 5, "kind": "other", "size": 11, "score": 0, "old": 1, "more": true}`),
		`/id: expected string or null, got number`,
		`/kind: expected "thing", got "other"`,
		`/more: not allowed here`,
		`/old: expected string or null, got number`,
		`/score: expected more than 0, got 0`,
		`/size: expected at most 10, got 11`)
	expect(t, "relative server", spec.Validate("GET", "/api/things/1", 200, "application/json", []byte(`{}`)), `body: missing required property "id"`)
}

func TestLoadErrors(t *testing.T) {
	for name, c := range map[string]struct{ document, want string }{
		"not YAML":            {"{\"openapi\": [", "not valid JSON or YAML"},
		"not an object":       {"- a\n- b\n", "not valid JSON or YAML: expected an object"},
		"empty":               {"", "not valid JSON or YAML"},
		"another document":    {"name: x\n", `no "openapi" field`},
		"Swagger 2":           {"swagger: '2.0'\npaths: {}\n", "Swagger 2.0 documents are not supported"},
		"version 4":           {"openapi: 4.0.0\npaths: {/a: {}}\n", `OpenAPI version "4.0.0" is not supported`},
		"paths is a list":     {"openapi: 3.0.0\npaths: [a]\n", `"paths" must be an object`},
		"no paths":            {"openapi: 3.0.0\ninfo: {title: x}\n", "describes no paths"},
		"path without slash":  {"openapi: 3.0.0\npaths: {pets: {}}\n", `the path "pets" must start with a slash`},
		"path is not an item": {"openapi: 3.0.0\npaths: {/pets: 3}\n", `the path "/pets" must be an object`},
		"reference to a file": {"openapi: 3.0.0\npaths:\n  /a:\n    get:\n      responses:\n        200:\n          content:\n            application/json:\n              schema: {$ref: './pet.yaml#/Pet'}\n",
			`the reference "./pet.yaml#/Pet" at /paths/~1a/get/responses/200/content/application~1json/schema points outside the document`},
		"reference to a URL": {"openapi: 3.0.0\npaths: {/a: {$ref: 'https://example.com/a.yaml'}}\n", "points outside the document"},
		"dangling reference": {"openapi: 3.0.0\npaths:\n  /a:\n    get:\n      responses:\n        200: {$ref: '#/components/responses/Nope'}\n",
			`the reference "#/components/responses/Nope" at /paths/~1a/get/responses/200 points at nothing`},
	} {
		_, err := Load("api.yaml", func(string) ([]byte, error) { return []byte(c.document), nil })
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.HasPrefix(err.Error(), "api.yaml: ") {
			t.Errorf("%s: err = %v, want it to mention %q", name, err, c.want)
		}
	}
	_, err := Load("gone.yaml", func(string) ([]byte, error) { return nil, os.ErrNotExist })
	if !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "gone.yaml") {
		t.Errorf("read error: %v", err)
	}
	if _, err := Load("testdata/missing.yaml", nil); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
}

func TestLoadPassesThePathToRead(t *testing.T) {
	asked := ""
	_, err := Load("some/dir/api.json", func(path string) ([]byte, error) {
		asked = path
		return []byte(spec31), nil
	})
	if err != nil || asked != "some/dir/api.json" {
		t.Errorf("asked for %q, err = %v", asked, err)
	}
}

// A schema the compiler rejects is a problem with the document, reported
// when a response needs it, and does not stop other operations.
func TestUnusableSchema(t *testing.T) {
	spec := inline(t, `openapi: 3.0.0
paths:
  /bad:
    get:
      responses:
        200: {content: {application/json: {schema: {type: 12}}}}
  /good:
    get:
      responses:
        200: {content: {application/json: {schema: {type: string}}}}
`)
	for i := 0; i < 2; i++ { // the second time from the cache
		got := spec.Validate("GET", "/bad", 200, "application/json", []byte(`1`))
		if len(got) != 1 || got[0].Kind != KindSpec || !strings.HasPrefix(got[0].Message, "the schema at /paths/~1bad/get/responses/200/content/application~1json/schema cannot be used: ") {
			t.Errorf("got %+v", got)
		}
	}
	expect(t, "other operations still work", spec.Validate("GET", "/good", 200, "application/json", []byte(`1`)), `body: expected string, got number`)
}

func TestSchemasAreCompiledOnce(t *testing.T) {
	spec := petstore(t)
	if len(spec.schemas) != 0 {
		t.Fatalf("%d schemas compiled before the first response", len(spec.schemas))
	}
	var first any
	for i := 0; i < 5; i++ {
		spec.Validate("GET", fmt.Sprintf("%s/pets/%d", base, i), 200, "application/json", []byte(goodPet))
		if len(spec.schemas) != 1 {
			t.Fatalf("%d cache entries after %d responses", len(spec.schemas), i+1)
		}
		for _, c := range spec.schemas {
			if first == nil {
				first = c.schema
			} else if first != any(c.schema) {
				t.Fatal("the schema was compiled again")
			}
		}
	}
	spec.Validate("GET", base+"/pets/7", 404, "application/json", []byte(`{}`))
	spec.Validate("GET", base+"/pets", 500, "application/problem+json", []byte(`{}`))
	if len(spec.schemas) != 3 {
		t.Errorf("%d cache entries, want 3", len(spec.schemas))
	}
}

// Load tests validate from many goroutines; run with -race.
func TestConcurrentValidate(t *testing.T) {
	spec := petstore(t)
	calls := []struct {
		method, url string
		status      int
		body, want  string
	}{
		{"GET", base + "/pets/7", 200, goodPet, ""},
		{"GET", base + "/pets/7", 200, `{"id": "7", "name": "x"}`, "/id: expected integer, got string"},
		{"GET", base + "/pets", 200, `{"items": [{"id": 1, "name": 2}]}`, "/items/0/name: expected string, got number"},
		{"GET", base + "/pets", 503, `{"code": 1, "message": "m"}`, ""},
		{"POST", base + "/pets", 201, `{"id": 1}`, `body: missing required property "name"`},
		{"GET", base + "/owners/a/pets/1", 200, `{"id": 1, "name": "n", "breed": "b"}`, ""},
		{"GET", base + "/shapes", 200, `[{"kind": "circle", "radius": 1}, 2]`, "/1: expected object, got number"},
		{"GET", base + "/ids", 200, `1.5`, "body: expected integer or string, got number"},
		{"GET", base + "/nope", 200, `{}`, "GET /v1/nope is not in the OpenAPI document"},
		{"GET", base + "/ping", 500, `{}`, "status 500 is not documented for GET /ping (documented: 2XX)"},
	}
	var wg sync.WaitGroup
	failures := make(chan string, 64)
	for worker := 0; worker < 32; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				c := calls[(worker+i)%len(calls)]
				if got := lines(spec.Validate(c.method, c.url, c.status, "application/json", []byte(c.body))); got != c.want {
					select {
					case failures <- fmt.Sprintf("%s %s: got %q, want %q", c.method, c.url, got, c.want):
					default:
					}
					return
				}
			}
		}(worker)
	}
	wg.Wait()
	close(failures)
	for failure := range failures {
		t.Error(failure)
	}
}

// The document the importer tests use must load here too: both read OpenAPI
// the same way.
func TestLoadsWhatTheImporterReads(t *testing.T) {
	path := "../importers/testdata/sync/v2.yaml"
	if format, err := importers.DetectFormat(path); err != nil || format != "openapi" {
		t.Skipf("no importer fixture: %v", err)
	}
	spec, err := Load(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "server base path /v2", spec.Validate("GET", "https://api.petshop.test/v2/animals/7", 200, "application/json", []byte(`{"tag": 1}`)),
		`body: missing required property "name"`, `/tag: expected string, got number`)
}

func BenchmarkValidate(b *testing.B) {
	spec := petstore(b)
	body := []byte(`{"items": [` + goodPet + `,` + goodPet + `,` + goodPet + `]}`)
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if problems := spec.Validate("GET", base+"/pets", 200, "application/json", body); len(problems) != 0 {
				b.Fatal(problems)
			}
		}
	})
}
