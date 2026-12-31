package parsehttp

import (
	"os"
	"strings"
	"testing"
)

func TestParseBlocks(t *testing.T) {
	content := `@port = 8080
@host = localhost

### Get User
# @name get-user
# Some comment here
GET http://{{host}}:{{port}}/users/1
Authorization: Bearer test-token

### Create User
# @name create-user
POST http://{{host}}:{{port}}/users
Content-Type: application/json

{
  "name": "Alice"
}

### Visual Divider ######

### Update User
PUT http://{{host}}:{{port}}/users/1
`

	blocks := ParseBlocks(content)
	// There are 5 blocks:
	// 1. Initial variables block
	// 2. Get User request block
	// 3. Create User request block
	// 4. Visual Divider block
	// 5. Update User request block
	if len(blocks) != 5 {
		t.Fatalf("expected 5 blocks, got %d", len(blocks))
	}

	b0 := blocks[0]
	if len(b0.Lines) != 3 {
		t.Errorf("expected block 0 to have 3 lines, got %d", len(b0.Lines))
	}
	if b0.Name != "" {
		t.Errorf("expected block 0 name to be empty, got %q", b0.Name)
	}

	b1 := blocks[1]
	if b1.Name != "get-user" {
		t.Errorf("expected block 1 name to be 'get-user', got %q", b1.Name)
	}

	b2 := blocks[2]
	if b2.Name != "create-user" {
		t.Errorf("expected block 2 name to be 'create-user', got %q", b2.Name)
	}
}

func TestWriteRequestToFile_CreateAndAppend(t *testing.T) {
	tmpFile, err := os.CreateTemp("", "test_editor_*.http")
	if err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}
	defer os.Remove(tmpFile.Name())
	tmpFile.Close()

	// 1. Create a request in a new/empty file
	req1 := RequestData{
		Name:    "get-status",
		Method:  "GET",
		URL:     "https://api.example.com/status",
		Headers: map[string]string{"Accept": "application/json"},
	}

	err = WriteRequestToFile(Disk{}, tmpFile.Name(), req1)
	if err != nil {
		t.Fatalf("WriteRequestToFile failed: %v", err)
	}

	contentBytes, err := os.ReadFile(tmpFile.Name())
	if err != nil {
		t.Fatalf("failed to read temp file: %v", err)
	}
	content := string(contentBytes)

	if !strings.Contains(content, "###") || !strings.Contains(content, "@name get-status") || !strings.Contains(content, "GET https://api.example.com/status") {
		t.Errorf("invalid formatted request in file: %q", content)
	}

	// 2. Append another request
	req2 := RequestData{
		Name:   "post-data",
		Method: "POST",
		URL:    "https://api.example.com/data",
		Body:   `{"val": 42}`,
	}

	err = WriteRequestToFile(Disk{}, tmpFile.Name(), req2)
	if err != nil {
		t.Fatalf("WriteRequestToFile failed to append: %v", err)
	}

	contentBytes, err = os.ReadFile(tmpFile.Name())
	if err != nil {
		t.Fatalf("failed to read temp file: %v", err)
	}
	content = string(contentBytes)

	blocks := ParseBlocks(content)
	if len(blocks) != 2 {
		t.Fatalf("expected 2 blocks after append, got %d", len(blocks))
	}
	if blocks[0].Name != "get-status" || blocks[1].Name != "post-data" {
		t.Errorf("incorrect block names after append: b0=%q, b1=%q", blocks[0].Name, blocks[1].Name)
	}
}

func TestWriteRequestToFile_UpdateWithCommentsPreserved(t *testing.T) {
	tmpFile, err := os.CreateTemp("", "test_editor_*.http")
	if err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}
	defer os.Remove(tmpFile.Name())
	tmpFile.Close()

	initialContent := `###
# This is an important developer comment!
# @name get-users
GET https://api.com/users
Accept: application/json
`
	err = os.WriteFile(tmpFile.Name(), []byte(initialContent), 0644)
	if err != nil {
		t.Fatalf("failed to write initial file: %v", err)
	}

	// Update only the URL and add a header, should merge and keep the comment
	updateReq := RequestData{
		Name:    "get-users",
		URL:     "https://api.com/v2/users",
		Headers: map[string]string{"Accept": "application/json", "X-Request-ID": "123"},
	}

	err = WriteRequestToFile(Disk{}, tmpFile.Name(), updateReq)
	if err != nil {
		t.Fatalf("failed to update request: %v", err)
	}

	contentBytes, err := os.ReadFile(tmpFile.Name())
	if err != nil {
		t.Fatalf("failed to read temp file: %v", err)
	}
	content := string(contentBytes)

	if !strings.Contains(content, "# This is an important developer comment!") {
		t.Error("lost developer comment during update")
	}
	if !strings.Contains(content, "GET https://api.com/v2/users") {
		t.Error("failed to update URL")
	}
	if !strings.Contains(content, "X-Request-ID: 123") {
		t.Error("failed to add/merge headers")
	}
}

func TestSaveVariableInFile(t *testing.T) {
	tmpFile, err := os.CreateTemp("", "test_editor_*.http")
	if err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}
	defer os.Remove(tmpFile.Name())
	tmpFile.Close()

	// 1. Save global variable in new file
	err = SaveVariableInFile(Disk{}, tmpFile.Name(), "host", "localhost", "")
	if err != nil {
		t.Fatalf("SaveVariableInFile failed: %v", err)
	}

	// 2. Save environment variable
	err = SaveVariableInFile(Disk{}, tmpFile.Name(), "token", "env-token", "dev")
	if err != nil {
		t.Fatalf("SaveVariableInFile failed: %v", err)
	}

	// 3. Write a request block
	req := RequestData{
		Name:   "ping",
		Method: "GET",
		URL:    "http://{{host}}/ping",
	}
	err = WriteRequestToFile(Disk{}, tmpFile.Name(), req)
	if err != nil {
		t.Fatalf("WriteRequestToFile failed: %v", err)
	}

	// 4. Save another variable (should append to variables block before the request)
	err = SaveVariableInFile(Disk{}, tmpFile.Name(), "port", "8080", "")
	if err != nil {
		t.Fatalf("SaveVariableInFile failed: %v", err)
	}

	// 5. Update an existing variable
	err = SaveVariableInFile(Disk{}, tmpFile.Name(), "host", "127.0.0.1", "")
	if err != nil {
		t.Fatalf("SaveVariableInFile failed: %v", err)
	}

	contentBytes, err := os.ReadFile(tmpFile.Name())
	if err != nil {
		t.Fatalf("failed to read temp file: %v", err)
	}
	content := string(contentBytes)

	if !strings.Contains(content, "@host = 127.0.0.1") {
		t.Error("failed to update global variable")
	}
	if strings.Contains(content, "@host = localhost") {
		t.Error("old global variable value still exists")
	}
	if !strings.Contains(content, "@env.dev.token = env-token") {
		t.Error("failed to save environment variable")
	}
	if !strings.Contains(content, "@port = 8080") {
		t.Error("failed to save new global variable")
	}

	// Verify that variable is inserted at the top / variables block before the request block
	lines := strings.Split(content, "\n")
	pingIdx := -1
	portIdx := -1
	for i, line := range lines {
		if strings.Contains(line, "@name ping") {
			pingIdx = i
		}
		if strings.Contains(line, "@port = 8080") {
			portIdx = i
		}
	}

	if pingIdx == -1 || portIdx == -1 || portIdx > pingIdx {
		t.Errorf("expected variables block before request block: portIdx=%d, pingIdx=%d", portIdx, pingIdx)
	}
}

func TestFormatRequestSeparatorHasLabel(t *testing.T) {
	cases := []struct {
		req  RequestData
		want string
	}{
		{RequestData{Name: "login", Method: "POST", URL: "/login"}, "### login\n"},
		{RequestData{Method: "GET", URL: "/me"}, "### GET /me\n"},
	}
	for _, c := range cases {
		out := FormatRequest(c.req, nil)
		if !strings.HasPrefix(out, c.want) {
			t.Fatalf("expected prefix %q, got %q", c.want, out)
		}
	}
}

func TestUpdateTouchesOnlyWhatChanged(t *testing.T) {
	const original = "@v = 1\n\n### login\n// why\n@name login\n@auth bearer {{t}}\n@no-history\nPOST https://x.test/a\n    ?b=1\nX-B: 1\n# note\nX-A: 2\n\n{\"a\": 1}\n\n< {\n  setVar('a', 1);\n}\n\n### next\nGET https://x.test/n\n"
	for _, tc := range []struct {
		req      RequestData
		old, new string
	}{
		{RequestData{Body: `{"a": 2}`}, `{"a": 1}`, `{"a": 2}`},
		{RequestData{PreScript: "  setVar('a', 2);"}, "('a', 1)", "('a', 2)"},
		{RequestData{Method: "PUT", URL: "https://x.test/z"}, "POST https://x.test/a\n    ?b=1", "PUT https://x.test/z"},
		{RequestData{Depends: "boot"}, "@no-history\n", "@no-history\n@depends boot\n"},
		{RequestData{Name: "signin"}, "### login\n// why\n@name login", "### signin\n// why\n@name signin"},
	} {
		path := t.TempDir() + "/f.http"
		if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := UpdateRequestInFile(Disk{}, path, "login", tc.req); err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(path)
		if want := strings.Replace(original, tc.old, tc.new, 1); string(got) != want {
			t.Errorf("%+v:\n%s\nwant:\n%s", tc.req, got, want)
		}
	}
	if err := WriteRequestToFile(Disk{}, t.TempDir()+"/n.http", RequestData{Name: "x", Method: "GET", URL: "/", Body: "a\n### b"}); err == nil {
		t.Error("a body that splits the file should be refused")
	}
}
