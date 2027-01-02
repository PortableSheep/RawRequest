package cli

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	SeverityError   = "error"
	SeverityWarning = "warning"
)

// Diagnostic points at something in a .http file that is wrong (error) or
// probably not what was meant (warning). Lines and columns are 1-based;
// EndColumn is one past the last character.
type Diagnostic struct {
	File      string `json:"file,omitempty"`
	Line      int    `json:"line"`
	Column    int    `json:"column"`
	EndLine   int    `json:"endLine"`
	EndColumn int    `json:"endColumn"`
	Severity  string `json:"severity"`
	Code      string `json:"code"`
	Message   string `json:"message"`
}

// report marks the text of line i (0-based), without its indentation.
func (p *fileParser) report(i int, severity, code, message string) {
	if i < 0 || i >= len(p.lines) {
		return
	}
	p.out.Diagnostics = append(p.out.Diagnostics, lineDiagnostic(p.lines[i], i+1, severity, code, message))
}

func lineDiagnostic(text string, line int, severity, code, message string) Diagnostic {
	start := len(text) - len(strings.TrimLeft(text, " \t"))
	end := len(strings.TrimRight(text, " \t\r"))
	if end <= start {
		end = start + 1
	}
	return Diagnostic{Line: line, Column: start + 1, EndLine: line, EndColumn: end + 1, Severity: severity, Code: code, Message: message}
}

var targetStart = regexp.MustCompile(`^(https?://|wss?://|grpcs?://|/|\{\{|localhost\b)`)

func looksLikeTarget(s string) bool { return targetStart.MatchString(strings.TrimSpace(s)) }

func isWord(s string) bool {
	for _, c := range s {
		if (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') {
			return false
		}
	}
	return s != ""
}

// scriptClosed reports whether an extracted script block has its end.
func scriptClosed(script string) bool {
	script = strings.TrimSpace(script)
	if open := strings.IndexByte(script, '{'); open >= 0 && strings.HasPrefix(script[open:], "{%") {
		return strings.HasSuffix(script, "%}")
	}
	return strings.HasSuffix(script, "}")
}

// authSchemes maps each @auth scheme to the fewest values it needs.
var authSchemes = map[string]int{"none": 0, "basic": 2, "digest": 2, "ntlm": 2, "bearer": 1, "apikey": 2, "aws": 1, "oauth2": 1}

func authProblem(auth []string) string {
	if len(auth) == 0 {
		return "@auth needs a scheme: basic, bearer, digest, ntlm, apikey, oauth2 or aws"
	}
	scheme := strings.ToLower(auth[0])
	if strings.Contains(scheme, "{{") {
		return ""
	}
	need, known := authSchemes[scheme]
	if !known {
		return fmt.Sprintf("@auth does not know %q; use basic, bearer, digest, ntlm, apikey, oauth2 or aws", auth[0])
	}
	if len(auth)-1 < need {
		usage := map[string]string{
			"basic": "@auth basic <user> <password>", "digest": "@auth digest <user> <password>", "ntlm": "@auth ntlm <user> <password>",
			"bearer": "@auth bearer <token>", "apikey": "@auth apikey <name> <value> [query]",
			"aws": "@auth aws access_key=... secret_key=... region=... service=...", "oauth2": "@auth oauth2 token_url=... client_id=...",
		}
		return "Incomplete; write " + usage[scheme]
	}
	return ""
}

// loadSpellings are the @load settings as they should be written, by the
// name parseLoadConfigText gives them. The many older aliases still work.
var loadSpellings = map[string][]string{
	"concurrent": {"users"}, "iterations": {"iterations"}, "duration": {"duration"}, "delay": {"delay"},
	"waitMin": {"waitMin"}, "waitMax": {"waitMax"}, "rampUp": {"rampUp"}, "spawnRate": {"spawnRate"},
	"start": {"start"}, "startUsers": {"startUsers"}, "max": {"max"}, "maxUsers": {"maxUsers"},
	"requestsPerSecond": {"rps"}, "failureRateThreshold": {"failRate", "failureRateThreshold"},
	"adaptive": {"adaptive"}, "adaptiveFailureRate": {"adaptiveFailRate", "adaptiveFailureRate"},
	"adaptiveWindow": {"adaptiveWindow"}, "adaptiveStable": {"adaptiveStable"},
	"adaptiveCooldown": {"adaptiveCooldown"}, "adaptiveBackoffStep": {"adaptiveBackoffStep"},
}

var loadKey = regexp.MustCompile(`([A-Za-z_][\w-]*)\s*(?:=|:)\s*("[^"]*"|'[^']*'|[^\s,]+)`)

// checkLoadKeys reports unknown and outdated @load settings in text, which
// was read from the span lines starting at line i (0-based).
func (p *fileParser) checkLoadKeys(i, span int, text string) {
	for _, m := range loadKey.FindAllStringSubmatch(text, -1) {
		key := m[1]
		spellings, known := loadSpellings[normalizeLoadKey(key)]
		var severity, code, message string
		switch {
		case !known:
			severity, code, message = SeverityWarning, "load-unknown-key", fmt.Sprintf("@load has no setting %q", key)
		case !containsFold(spellings, key) && !strings.EqualFold(key, normalizeLoadKey(key)):
			severity, code = SeverityWarning, "load-alias"
			message = fmt.Sprintf("Write %q as %q; the old spelling still works but may be removed", key, spellings[0])
		default:
			continue
		}
		// Point at the key itself on whichever of the lines has it.
		line := i
		for l := i; l < i+span && l < len(p.lines); l++ {
			if loadKeyAt(p.lines[l], key) >= 0 {
				line = l
				break
			}
		}
		if line >= len(p.lines) {
			continue
		}
		d := lineDiagnostic(p.lines[line], line+1, severity, code, message)
		if at := loadKeyAt(p.lines[line], key); at >= 0 {
			d.Column, d.EndColumn = at+1, at+1+len(key)
		}
		p.out.Diagnostics = append(p.out.Diagnostics, d)
	}
}

// loadKeyAt finds key where it is a setting's name, not part of another word.
func loadKeyAt(line, key string) int {
	for from := 0; ; {
		at := strings.Index(line[from:], key)
		if at < 0 {
			return -1
		}
		at += from
		end := at + len(key)
		before := at == 0 || strings.ContainsRune(" \t,", rune(line[at-1]))
		after := end < len(line) && strings.ContainsRune("=: \t", rune(line[end]))
		if before && after {
			return at
		}
		from = end
	}
}

func containsFold(list []string, s string) bool {
	for _, item := range list {
		if strings.EqualFold(item, s) {
			return true
		}
	}
	return false
}
