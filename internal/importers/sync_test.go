package importers_test

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"rawrequest/internal/cli"
	"rawrequest/internal/importers"
)

var syncDay = importers.SyncOptions{Now: time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)}

const syncData = "testdata/sync"

// readTree returns every file under dir by its slash-separated relative path.
func readTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(dir, path)
		files[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// syncDir runs a sync and applies it to a copy of the folder's files.
func syncDir(t *testing.T, spec, dir string, opts importers.SyncOptions) (*importers.SyncResult, map[string]string) {
	t.Helper()
	result, err := importers.SyncOpenAPI(spec, dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	if _, err := os.Stat(dir); err == nil {
		files = readTree(t, dir)
	}
	for _, f := range result.Files {
		if before, existed := files[f.Name]; existed == f.Created || before != f.Original {
			t.Errorf("%s: Created=%v, but existed=%v; or Original differs from the file", f.Name, f.Created, existed)
		}
		files[f.Name] = f.Content
	}
	return result, files
}

func operations(changes []importers.SyncChange) string {
	var out []string
	for _, c := range changes {
		out = append(out, c.Operation+" @ "+c.File)
	}
	sort.Strings(out)
	return strings.Join(out, "; ")
}

func writeSpec(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "spec.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func diffLines(t *testing.T, name, got, want string) {
	t.Helper()
	if got == want {
		return
	}
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(g) || i < len(w); i++ {
		var a, b string
		if i < len(g) {
			a = g[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if a != b {
			t.Errorf("%s differs at line %d:\n got: %q\nwant: %q", name, i+1, a, b)
			return
		}
	}
}

// The first import of version 1 is the starting point of the golden test
// below; this pins the marker format.
func TestSyncImportWritesOperationMarkers(t *testing.T) {
	result, err := importers.ImportPaths([]string{filepath.Join(syncData, "v1.yaml")})
	if err != nil {
		t.Fatal(err)
	}
	want, _ := os.ReadFile(filepath.Join(syncData, "v1.http"))
	check(t, "file name", result.Files[0].Name, "Pet Shop.http")
	diffLines(t, "v1.http", result.Files[0].Content, string(want))
	for _, marker := range []string{
		"### health\n# @operation GET /health health\n@name health\n",
		"### Get an owner\n# @operation GET /owners/{ownerId}\n@name Get an owner\n",
		"### Delete a pet\n# @operation DELETE /pets/{petId} deletePet\n",
	} {
		if !strings.Contains(result.Files[0].Content, marker) {
			t.Errorf("missing %q", marker)
		}
	}
}

// The marker must be a comment to the parser: the requests are the same with
// and without it.
func TestSyncMarkerDoesNotChangeRequests(t *testing.T) {
	content, err := os.ReadFile(filepath.Join(syncData, "v1.http"))
	if err != nil {
		t.Fatal(err)
	}
	// An ordinary comment in its place, so that line numbers stay the same.
	stripped := regexp.MustCompile(`(?m)^# @operation .*$`).ReplaceAllString(string(content), "# a comment")
	if stripped == string(content) {
		t.Fatal("no markers in the fixture")
	}
	with, without := cli.ParseHttpFile(string(content)), cli.ParseHttpFile(stripped)
	if len(with.Requests) != 6 || !reflect.DeepEqual(with, without) {
		t.Errorf("the marker changed the parsed file:\n%+v\n%+v", with, without)
	}
}

// Import version 1, edit it by hand (testdata/sync/edited), sync version 2:
// the outcome must be exactly testdata/sync/synced.
func TestSyncKeepsHandEditsGolden(t *testing.T) {
	dir := t.TempDir()
	edited := readTree(t, filepath.Join(syncData, "edited"))
	writeTree(t, dir, edited)
	result, got := syncDir(t, filepath.Join(syncData, "v2.yaml"), dir, syncDay)

	want := readTree(t, filepath.Join(syncData, "synced"))
	if len(got) != len(want) {
		t.Errorf("got %d files, want %d", len(got), len(want))
	}
	for name, content := range want {
		diffLines(t, name, got[name], content)
	}
	check(t, "added", operations(result.Added), "GET /owners @ owners.http; GET /stores/{storeId} @ Pet Shop.http; POST /animals/{id}/photo @ Pet Shop.http")
	check(t, "updated", operations(result.Updated), "GET /animals/{id} @ Pet Shop.http; GET /healthz @ Pet Shop.http; PUT /pets @ Pet Shop.http")
	check(t, "removed", operations(result.Removed), "DELETE /pets/{petId} @ Pet Shop.http")
	if result.Unchanged != 2 || len(result.Marked) != 0 {
		t.Errorf("unchanged = %d, marked = %d", result.Unchanged, len(result.Marked))
	}
	if _, changed := got["other.http"]; !changed || got["other.http"] != edited["other.http"] {
		t.Error("an unrelated file was touched")
	}
	for _, f := range result.Files {
		if f.Name == "other.http" {
			t.Error("other.http is listed as changed")
		}
	}
	// SyncOpenAPI itself writes nothing.
	if !reflect.DeepEqual(readTree(t, dir), edited) {
		t.Error("SyncOpenAPI changed the folder")
	}

	// Only these lines of the edited file may differ; every other line of it
	// must still be there, in order.
	changedLines := map[string]string{
		"# @operation GET /health health":              "# @operation GET /healthz health",
		"GET {{baseUrl}}/health":                       "GET {{baseUrl}}/healthz",
		"# @operation POST /pets createPet":            "# @operation PUT /pets createPet",
		"POST {{baseUrl}}/pets?dryRun=false HTTP/1.1":  "PUT {{baseUrl}}/pets?dryRun=false HTTP/1.1",
		"# @operation GET /pets/{petId} getPet":        "# @operation GET /animals/{id} getPet",
		"GET {{baseUrl}}/pets/{{petId}}?include=owner": "GET {{baseUrl}}/animals/{{id}}?include=owner",
	}
	for name, before := range edited {
		after := strings.Split(got[name], "\n")
		at := 0
		for _, line := range strings.Split(before, "\n") {
			if replaced, ok := changedLines[line]; ok && name == "Pet Shop.http" {
				line = replaced
			}
			for at < len(after) && after[at] != line {
				at++
			}
			if at == len(after) {
				t.Fatalf("%s: the line %q was lost or moved", name, line)
			}
			at++
		}
	}

	// The synced files still parse into what the user wrote.
	file := cli.ParseHttpFile(got["Pet Shop.http"])
	makePet := find(t, file, "makePet")
	check(t, "method and url", makePet.Method+" "+makePet.URL, "PUT {{baseUrl}}/pets?dryRun=false")
	check(t, "user header", makePet.Headers["Idempotency-Key"], "{{$uuid}}")
	check(t, "depends", makePet.Depends, "login")
	if !strings.Contains(makePet.Body, `"vaccinated": true`) || !strings.Contains(makePet.PreScript, "setVar('petName'") || !strings.Contains(makePet.PostScript, "setVar('petId'") {
		t.Errorf("body or scripts were lost: %+v", makePet)
	}
	check(t, "moved path", find(t, file, "Get a pet").URL, "{{baseUrl}}/animals/{{id}}?include=owner")
	check(t, "new variable and kept ones", file.Variables["id"]+"|"+file.Variables["petId"]+"|"+file.Variables["baseUrl"], "7|1337|http://localhost:8080/v1")
	check(t, "unique name", find(t, file, "Get a pet 2").URL, "{{baseUrl}}/stores/{{storeId}}")
	check(t, "hand-written request", find(t, file, "login").URL, "{{baseUrl}}/auth/login")
	check(t, "removed request still runs", find(t, file, "Delete a pet").Headers["X-Confirm"], "yes")
	if len(file.Requests) != 9 {
		t.Errorf("got %d requests, want 9", len(file.Requests))
	}
	check(t, "request added to its group's file", find(t, cli.ParseHttpFile(got["owners.http"]), "List owners").URL, "{{baseUrl}}/owners")
}

// A second sync changes nothing, and the removal comment is written once even
// when the date moves on.
func TestSyncIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	synced := readTree(t, filepath.Join(syncData, "synced"))
	writeTree(t, dir, synced)
	later := importers.SyncOptions{Now: syncDay.Now.AddDate(0, 1, 0)}
	result, got := syncDir(t, filepath.Join(syncData, "v2.yaml"), dir, later)
	if len(result.Files) != 0 || !reflect.DeepEqual(got, synced) {
		t.Errorf("the second sync changed %d files", len(result.Files))
	}
	if len(result.Added)+len(result.Updated) != 0 || result.Unchanged != 8 {
		t.Errorf("added %d, updated %d, unchanged %d", len(result.Added), len(result.Updated), result.Unchanged)
	}
	// Still reported, so the user does not forget it.
	check(t, "removed", operations(result.Removed), "DELETE /pets/{petId} @ Pet Shop.http")
	if n := strings.Count(got["Pet Shop.http"], "# Removed from the OpenAPI document on"); n != 1 {
		t.Errorf("%d removal comments", n)
	}
}

// Syncing the unedited import with the document it came from is a no-op.
func TestSyncUnchangedDocument(t *testing.T) {
	dir := t.TempDir()
	v1, _ := os.ReadFile(filepath.Join(syncData, "v1.http"))
	writeTree(t, dir, map[string]string{"Pet Shop.http": string(v1)})
	result, _ := syncDir(t, filepath.Join(syncData, "v1.yaml"), dir, syncDay)
	if len(result.Files)+len(result.Added)+len(result.Updated)+len(result.Removed) != 0 || result.Unchanged != 6 {
		t.Errorf("%+v", result)
	}
}

// With nothing in the folder, a sync is a plain import.
func TestSyncIntoEmptyFolderImports(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing", "api")
	result, got := syncDir(t, filepath.Join(syncData, "v1.yaml"), dir, syncDay)
	want, _ := os.ReadFile(filepath.Join(syncData, "v1.http"))
	if len(result.Files) != 1 || !result.Files[0].Created {
		t.Fatalf("%+v", result.Files)
	}
	diffLines(t, "Pet Shop.http", got["Pet Shop.http"], string(want))
	if len(result.Added) != 6 {
		t.Errorf("added %d", len(result.Added))
	}
}

const tinySpec = `openapi: 3.0.3
info: {title: Tiny}
servers: [{url: https://tiny.test}]
paths:
  /a: {get: {operationId: getA}}
  /b/{id}:
    get: {operationId: getB, parameters: [{name: id, in: path, required: true, schema: {type: integer, example: 3}}]}
`

// Files written before markers existed are recognised by method and path and
// get a marker; nothing else in them changes.
func TestSyncMarksRequestsOfAnOlderImport(t *testing.T) {
	dir := t.TempDir()
	old := "# Imported from OpenAPI: Tiny\n\n@baseUrl = https://tiny.test\n@id = 3\n\n### getA\n@name getA\nGET {{baseUrl}}/a\nX-Mine: 1\n\n### renamed\n@name renamed\nGET https://other.test/b/{{id}}?x=1\n"
	writeTree(t, dir, map[string]string{"Tiny.http": old})
	result, got := syncDir(t, writeSpec(t, tinySpec), dir, syncDay)
	want := "# Imported from OpenAPI: Tiny\n\n@baseUrl = https://tiny.test\n@id = 3\n\n### getA\n# @operation GET /a getA\n@name getA\nGET {{baseUrl}}/a\nX-Mine: 1\n\n### renamed\n# @operation GET /b/{id} getB\n@name renamed\nGET https://other.test/b/{{id}}?x=1\n"
	check(t, "content", got["Tiny.http"], want)
	if len(result.Marked) != 2 || len(result.Added) != 0 || result.Unchanged != 2 {
		t.Errorf("%+v", result)
	}
	// And the next sync finds them by the marker.
	writeTree(t, dir, got)
	if result, _ := syncDir(t, writeSpec(t, tinySpec), dir, syncDay); len(result.Files) != 0 || len(result.Marked) != 0 {
		t.Errorf("second sync: %+v", result)
	}
}

func TestSyncKeepsWindowsLineEndings(t *testing.T) {
	dir := t.TempDir()
	file := "@baseUrl = https://tiny.test\r\n\r\n### a\r\n# @operation GET /old getA\r\n@name a\r\nGET {{baseUrl}}/old\r\nX-Mine: 1\r\n\r\n### gone\r\n# @operation GET /gone\r\nGET {{baseUrl}}/gone"
	writeTree(t, dir, map[string]string{"Tiny.http": file})
	_, got := syncDir(t, writeSpec(t, tinySpec), dir, syncDay)
	want := "@baseUrl = https://tiny.test\r\n@id = 3\r\n\r\n### a\r\n# @operation GET /a getA\r\n@name a\r\nGET {{baseUrl}}/a\r\nX-Mine: 1\r\n\r\n### gone\r\n# @operation GET /gone\r\n# Removed from the OpenAPI document on 2026-12-31\r\nGET {{baseUrl}}/gone\r\n" +
		"\r\n### getB\r\n# @operation GET /b/{id} getB\r\n@name getB\r\nGET {{baseUrl}}/b/{{id}}\r\n"
	check(t, "content", got["Tiny.http"], want)
	if strings.Contains(strings.ReplaceAll(got["Tiny.http"], "\r\n", ""), "\n") {
		t.Error("a bare line feed was written into a CRLF file")
	}
}

// Text that looks like a marker or a request line inside a script or a body
// is not one.
func TestSyncIgnoresMarkersInScriptsAndBodies(t *testing.T) {
	dir := t.TempDir()
	file := "@baseUrl = https://tiny.test\n@id = 3\n\n### a\n# @operation GET /old getA\n< {\n  // # @operation GET /zzz\n  delete globalThis.cache;\n  GET /not/a/request\n}\nGET {{baseUrl}}/old\n\n### text\nPOST {{baseUrl}}/echo\nContent-Type: text/plain\n\n# @operation GET /b/{id} getB\nGET {{baseUrl}}/b/{{id}}\n"
	writeTree(t, dir, map[string]string{"Tiny.http": file})
	result, got := syncDir(t, writeSpec(t, tinySpec), dir, syncDay)
	want := strings.Replace(strings.Replace(file, "# @operation GET /old getA", "# @operation GET /a getA", 1), "}\nGET {{baseUrl}}/old", "}\nGET {{baseUrl}}/a", 1) +
		"\n### getB\n# @operation GET /b/{id} getB\n@name getB\nGET {{baseUrl}}/b/{{id}}\n"
	check(t, "content", got["Tiny.http"], want)
	check(t, "added", operations(result.Added), "GET /b/{id} @ Tiny.http")
	check(t, "updated", operations(result.Updated), "GET /a @ Tiny.http")
}

// A request line the user rewrote so that the old path is gone is replaced,
// with a warning that quotes what was there.
func TestSyncReplacesARewrittenRequestLine(t *testing.T) {
	dir := t.TempDir()
	file := "@baseUrl = https://tiny.test\n@id = 3\n\n### a\n# @operation GET /old getA\nGET https://elsewhere.test/custom\nX-Mine: 1\n\n### b\n# @operation GET /b/{id} getB\nGET {{baseUrl}}/b/{{id}}\n"
	writeTree(t, dir, map[string]string{"Tiny.http": file})
	result, got := syncDir(t, writeSpec(t, tinySpec), dir, syncDay)
	want := strings.Replace(strings.Replace(file, "/old getA", "/a getA", 1), "GET https://elsewhere.test/custom", "GET {{baseUrl}}/a", 1)
	check(t, "content", got["Tiny.http"], want)
	if !strings.Contains(strings.Join(result.Warnings, "\n"), "GET https://elsewhere.test/custom") {
		t.Errorf("warnings: %q", result.Warnings)
	}
}

// An operation that returns to the document loses its removal comment.
func TestSyncRestoresAReturnedOperation(t *testing.T) {
	dir := t.TempDir()
	file := "@baseUrl = https://tiny.test\n@id = 3\n\n### a\n# @operation GET /a getA\n# Removed from the OpenAPI document on 2026-01-01\nGET {{baseUrl}}/a\n\n### b\n# @operation GET /b/{id} getB\nGET {{baseUrl}}/b/{{id}}\n"
	writeTree(t, dir, map[string]string{"Tiny.http": file})
	result, got := syncDir(t, writeSpec(t, tinySpec), dir, syncDay)
	check(t, "content", got["Tiny.http"], strings.Replace(file, "# Removed from the OpenAPI document on 2026-01-01\n", "", 1))
	check(t, "updated", operations(result.Updated), "GET /a @ Tiny.http")
}

// Variables are added below existing ones, or at the top of a file without
// any.
func TestSyncDeclaresNewPathVariables(t *testing.T) {
	for name, c := range map[string]struct{ file, want string }{
		"no variables":  {"### a\n# @operation GET /a getA\nGET https://tiny.test/a\n", "@baseUrl = https://tiny.test\n@id = 3\n\n### a\n# @operation GET /a getA\nGET https://tiny.test/a\n"},
		"comment first": {"# Mine\n\n### a\n# @operation GET /a getA\nGET https://tiny.test/a\n", "# Mine\n\n@baseUrl = https://tiny.test\n@id = 3\n\n### a\n# @operation GET /a getA\nGET https://tiny.test/a\n"},
		"environments":  {"@env.dev.baseUrl = http://localhost\n@env.dev.id = 9\n\n### a\n# @operation GET /a getA\nGET {{baseUrl}}/a\n", "@env.dev.baseUrl = http://localhost\n@env.dev.id = 9\n\n### a\n# @operation GET /a getA\nGET {{baseUrl}}/a\n"},
	} {
		dir := t.TempDir()
		writeTree(t, dir, map[string]string{"Tiny.http": c.file})
		_, got := syncDir(t, writeSpec(t, tinySpec), dir, syncDay)
		check(t, name, got["Tiny.http"], c.want+"\n### getB\n# @operation GET /b/{id} getB\n@name getB\nGET {{baseUrl}}/b/{{id}}\n")
	}
}

func TestSyncRejectsOtherFormats(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(path, []byte(`{"info": {"name": "C"}, "item": []}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := importers.SyncOpenAPI(path, t.TempDir(), syncDay); err == nil || !strings.Contains(err.Error(), "OpenAPI documents only") {
		t.Errorf("err = %v", err)
	}
	if _, err := importers.SyncOpenAPI(filepath.Join(t.TempDir(), "none.yaml"), t.TempDir(), syncDay); err == nil {
		t.Error("a missing document was accepted")
	}
}
