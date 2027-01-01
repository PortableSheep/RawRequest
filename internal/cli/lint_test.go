package cli

import (
	"strings"
	"testing"
)

func codes(diags []Diagnostic) map[string]int {
	out := map[string]int{}
	for _, d := range diags {
		out[d.Code] = d.Line
	}
	return out
}

func TestParserDiagnostics(t *testing.T) {
	cases := []struct {
		name, content, code string
		line                int
		severity            string
	}{
		{"typo in method", "GTE https://example.com\n", "unknown-method", 1, SeverityError},
		{"text before any request", "hello there\n\nGET https://example.com\n", "outside-request", 1, SeverityWarning},
		{"two request lines", "GET https://a.example\nGET https://b.example\n", "second-request-line", 2, SeverityWarning},
		{"broken env line", "@env.dev = x\nGET https://a.example\n", "bad-env", 1, SeverityError},
		{"bad timeout", "@timeout soon\nGET https://a.example\n", "bad-timeout", 1, SeverityError},
		{"unknown auth", "@auth kerberos a b\nGET https://a.example\n", "bad-auth", 1, SeverityError},
		{"incomplete auth", "@auth basic onlyuser\nGET https://a.example\n", "bad-auth", 1, SeverityError},
		{"empty name", "@name\nGET https://a.example\n", "empty-name", 1, SeverityError},
		{"directive at the end", "GET https://a.example\n\n###\n@name orphan\n", "directive-without-request", 4, SeverityWarning},
		{"unclosed script", "GET https://a.example\n\n> {\n  assert(true);\n", "script-not-closed", 3, SeverityError},
		{"unknown load key", "@load users=2 bananas=3\nGET https://a.example\n", "load-unknown-key", 1, SeverityWarning},
		{"old load spelling", "@load concurrency=2\nGET https://a.example\n", "load-alias", 1, SeverityWarning},
		{"bad retry", "@retry often\nGET https://a.example\n", "bad-retry", 1, SeverityError},
		{"bad delay", "@delay later\nGET https://a.example\n", "bad-delay", 1, SeverityError},
		{"bad expect", "@expect status is 200\nGET https://a.example\n", "bad-expect", 1, SeverityError},
		{"bad if", "@if {{x}}\nGET https://a.example\n", "bad-if", 1, SeverityError},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			diags := ParseHttpFile(c.content).Diagnostics
			for _, d := range diags {
				if d.Code == c.code {
					if d.Line != c.line || d.Severity != c.severity {
						t.Errorf("got line %d %s, want line %d %s", d.Line, d.Severity, c.line, c.severity)
					}
					if d.Column < 1 || d.EndColumn <= d.Column || d.Message == "" {
						t.Errorf("unusable position or message: %+v", d)
					}
					return
				}
			}
			t.Errorf("no %q in %+v", c.code, diags)
		})
	}
}

func TestCleanFilesHaveNoDiagnostics(t *testing.T) {
	content := `# A comment
@baseUrl = https://example.com
@env.dev.token = abc

### Login
# @name login
@timeout 5s
@auth basic user pass
@load users=5 duration=10s rampUp=2s rps=20 failRate=5%
POST {{baseUrl}}/login
  ?a=1
  &b=2
Content-Type: application/json

< {
  setVar('started', String(Date.now()));
}

{
  "user": "x"
}

> {
  assert(response.status === 200, "ok");
}

### Next
@name next
@depends login
@retry 3 1s
@expect status == 200
GET {{baseUrl}}/me
Authorization: Bearer {{login.response.body.token}}
X-Started: {{started}}
X-Id: {{$uuid}}
X-Secret: {{secret:apiKey}}

###
@mock
GET /users/{{id}}

{ "id": "{{id}}" }
`
	if diags := Lint(content, LintOptions{}); len(diags) != 0 {
		t.Errorf("unexpected: %+v", diags)
	}
}

func TestLintFindsWhatTheParserCannot(t *testing.T) {
	content := `@known = 1

### one
@name one
@depends nobody
GET https://example.com/{{known}}/{{unknown}}

### two
@name one
@depends other.http#login
GET https://example.com/{{login.response.body.id}}/{{devOnly}}

### a
@name a
@depends b
GET https://example.com

### b
@name b
@depends a
GET https://example.com

> {
  // {{notAVariable}} inside a script is JavaScript's business
}
`
	diags := Lint(content, LintOptions{File: "x.http"})
	got := codes(diags)
	for code, line := range map[string]int{"unknown-depends": 5, "duplicate-name": 9} {
		if got[code] != line {
			t.Errorf("%s on line %d, want %d (%+v)", code, got[code], line, diags)
		}
	}
	if got["depends-cycle"] == 0 {
		t.Error("the a <-> b cycle was not reported")
	}
	var unknown []string
	for _, d := range diags {
		if d.File != "x.http" {
			t.Errorf("file not set: %+v", d)
		}
		if d.Code == "unknown-variable" {
			unknown = append(unknown, d.Message[strings.Index(d.Message, "{{"):strings.Index(d.Message, "}}")+2])
			if d.Column < 2 {
				t.Errorf("should point at the placeholder: %+v", d)
			}
		}
	}
	if strings.Join(unknown, " ") != "{{unknown}} {{devOnly}}" {
		t.Errorf("unknown variables = %v", unknown)
	}

	ws := newWorkspaceEnv()
	_ = ws.apply(EnvJSONFile, []byte(`{"dev":{"devOnly":"1"},"$shared":{"unknown":"1"}}`))
	for _, d := range Lint(content, LintOptions{Workspace: ws}) {
		if d.Code == "unknown-variable" {
			t.Errorf("the environment files define this: %s", d.Message)
		}
	}
	// Limited to an environment that lacks it, it is unknown again.
	found := false
	for _, d := range Lint(content, LintOptions{Workspace: ws, Environment: "prod"}) {
		found = found || d.Code == "unknown-variable" && strings.Contains(d.Message, "devOnly")
	}
	if !found {
		t.Error("devOnly is not defined for prod")
	}
	if n := len(Lint(content, LintOptions{SyntaxOnly: true})); n != 0 {
		t.Errorf("syntax-only found %d", n)
	}
}

func TestRequestPositions(t *testing.T) {
	parsed := ParseHttpFile("# intro\n\n### first\n# @name first\nGET https://a.example\nAccept: */*\n\n### second\n@name second\n@depends first\nPOST https://b.example\n\n{\n  \"a\": 1\n}\n\n> {\n  assert(true);\n}\n\n")
	a, b := parsed.Requests[0], parsed.Requests[1]
	if a.Line != 5 || a.NameLine != 4 || a.EndLine != 6 {
		t.Errorf("first: line %d name %d end %d", a.Line, a.NameLine, a.EndLine)
	}
	if b.Line != 11 || b.NameLine != 9 || b.DependsLine != 10 || b.EndLine != 19 {
		t.Errorf("second: line %d name %d depends %d end %d", b.Line, b.NameLine, b.DependsLine, b.EndLine)
	}
	if len(b.ScriptLines) != 1 || b.ScriptLines[0] != [2]int{17, 19} {
		t.Errorf("script lines = %v", b.ScriptLines)
	}
}
