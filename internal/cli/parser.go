package cli

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"rawrequest/internal/engine"
	sh "rawrequest/internal/scripthelpers"
)

// The grammar implemented here is mirrored by the editor's parser in
// frontend/src/app/services/parser/parse-http-file.ts. Both are held to
// testdata/http-corpus; change them together and add a case there.

// ParsedHttpFile represents a parsed .http file
type ParsedHttpFile struct {
	Requests     []Request
	Environments map[string]map[string]string
	Variables    map[string]string
	Groups       []string
	DisplayName  string
	// Diagnostics are what the parser could not use or had to guess at. The
	// file is still parsed as far as possible; see Lint for the full checks.
	Diagnostics []Diagnostic `json:"-"`
}

// Request represents an HTTP request from the file
type Request struct {
	Name       string            `json:"name,omitempty"`
	Title      string            `json:"title,omitempty"` // "### title", for display only
	Method     string            `json:"method"`
	URL        string            `json:"url"`
	Headers    map[string]string `json:"headers"` // repeats are joined with "\n"
	Body       string            `json:"body,omitempty"`
	PreScript  string            `json:"preScript,omitempty"`
	PostScript string            `json:"postScript,omitempty"`
	Group      string            `json:"group,omitempty"`
	Depends    string            `json:"depends,omitempty"`
	Timeout    int               `json:"-"` // milliseconds; mirrors Options.Timeout
	LoadConfig map[string]any    `json:"loadTest,omitempty"`
	IsMock     bool              `json:"isMock,omitempty"`
	NoHistory  bool              `json:"noHistory,omitempty"`
	Options    engine.Options    `json:"options"`
	// Flow control and checks; see flow.go. Kept as written, so they may
	// contain {{placeholders}}.
	Retry   string   `json:"retry,omitempty"`
	Delay   string   `json:"delay,omitempty"`
	If      string   `json:"if,omitempty"`
	Skip    bool     `json:"skip,omitempty"`
	Expect  []string `json:"expect,omitempty"`
	Save    string   `json:"save,omitempty"`
	OpenAPI string   `json:"openapi,omitempty"`

	// Where it is in the file, 1-based; 0 for what is not there.
	Line        int `json:"-"` // the request line
	EndLine     int `json:"-"` // its last line
	NameLine    int `json:"-"`
	DependsLine int `json:"-"`
	// ScriptLines are the [first, last] lines of its script blocks.
	ScriptLines [][2]int `json:"-"`
}

var (
	envVarRegex    = regexp.MustCompile(`^@env\.([\w-]+)\.([\w.-]+)\s*(?:=|\s+)\s*(.+)$`)
	globalVarRegex = regexp.MustCompile(`^@([\w.-]+)\s*=?\s*(.*)$`)
	assignRegex    = regexp.MustCompile(`^@[\w.-]+\s*=`)
	methodRegex    = regexp.MustCompile(`(?i)^(GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS|TRACE|CONNECT|GRAPHQL|WEBSOCKET|WS|GRPC)\s+(.+)$`)
	bodyMethodLine = regexp.MustCompile(`^(GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS|TRACE|CONNECT|GRAPHQL|WEBSOCKET|WS|GRPC)\s+(https?://|wss?://|grpcs?://|/|\{\{|localhost\b)\S*(\s+HTTP/\S+)?$`)
	httpVersion    = regexp.MustCompile(`\s+HTTP/\d(\.\d)?$`)
	headerRegex    = regexp.MustCompile("^([A-Za-z0-9!#$%&'*+.^_`|~-]+)\\s*:\\s*(.*)$")
	directiveRegex = regexp.MustCompile(`^@(name|depends|group|load|timeout|no-history|no-redirect|no-cookies|no-cookie-jar|insecure|proxy|ca|cert|proto|auth|mock|mockinit|retry|delay|if|skip|expect|save|openapi)(\s|$)`)
	commentedName  = regexp.MustCompile(`^(?:#|//)\s*@(name\s+\S|no-redirect\s*$|no-cookie-jar\s*$)`)
	authToken      = regexp.MustCompile(`(?:\{\{[^}]*\}\}|"[^"]*"|'[^']*'|[^\s"'])+|["']\S*`)
)

type fileParser struct {
	lines   []string
	out     *ParsedHttpFile
	pending Request
	current *Request
	inBody  bool
	body    []string
	// Set once the body has text; the first line of it that is no comment.
	hasBody       bool
	firstBodyLine string
	// pendingLine is the first directive waiting for a request line.
	pendingLine   int
	separatorLine int // the ### line being read
	lastLine      int // last line with content in the current request
}

// ParseHttpFile parses an .http file content and returns structured data
func ParseHttpFile(content string) *ParsedHttpFile {
	p := &fileParser{
		lines: strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n"),
		out: &ParsedHttpFile{
			Requests:     []Request{},
			Environments: make(map[string]map[string]string),
			Variables:    make(map[string]string),
			Groups:       []string{},
		},
	}
	for i := 0; i < len(p.lines); {
		i += p.step(i)
	}
	p.finalize()
	if p.pendingLine > 0 {
		p.report(p.pendingLine-1, SeverityWarning, "directive-without-request", "No request follows this directive, so it has no effect")
	}
	if n := len(p.out.Requests); p.pending.Group != "" && n > 0 && p.out.Requests[n-1].Group == "" {
		p.out.Requests[n-1].Group = p.pending.Group // trailing "### group: X"
	}
	return p.out
}

// step handles the line at i and returns how many lines it consumed.
func (p *fileParser) step(i int) int {
	raw := p.lines[i]
	line := strings.TrimSpace(raw)

	if isSeparatorLine(line) {
		p.finalize()
		p.separatorLine = i + 1
		p.separator(line)
		return 1
	}
	if script, n := extractScript(p.lines, i); n > 0 {
		target := p.current
		if target == nil {
			target = &p.pending
		}
		target.ScriptLines = append(target.ScriptLines, [2]int{i + 1, i + n})
		if p.current != nil {
			p.lastLine = i + n
		}
		if !scriptClosed(script) {
			p.report(i, SeverityError, "script-not-closed", "This script block is never closed; end it with }")
		}
		if line[0] == '<' {
			target.PreScript = script
		} else {
			target.PostScript = script
		}
		return n
	}
	if p.current != nil && p.inBody {
		return p.bodyLine(i, raw, line)
	}
	if line == "" {
		p.inBody = p.current != nil
		return 1
	}
	if isComment(line) {
		if commentedName.MatchString(line) {
			return p.directive(i, strings.TrimSpace(strings.TrimLeft(line, "#/")))
		}
		return 1
	}
	if line[0] == '@' {
		return p.directive(i, line)
	}
	if m := methodRegex.FindStringSubmatch(line); m != nil {
		// One request line per block; a second one directly below is ignored.
		if p.current == nil {
			return p.start(i, strings.ToUpper(m[1]), m[2])
		}
		if p.current.Method != "MOCKINIT" {
			p.report(i, SeverityWarning, "second-request-line", "A request has one request line, so this one is ignored; start the next request with ###")
			return 1
		}
	}
	if p.current == nil {
		if word, rest, ok := strings.Cut(line, " "); ok && looksLikeTarget(rest) && isWord(word) {
			p.report(i, SeverityError, "unknown-method", fmt.Sprintf("%q is not a method RawRequest knows (GET, POST, PUT, PATCH, DELETE, HEAD, OPTIONS, GRAPHQL, WEBSOCKET, GRPC, ...)", word))
		} else {
			p.report(i, SeverityWarning, "outside-request", "This line is not part of a request and is ignored; a request starts with a line such as GET https://example.com")
		}
		return 1
	}
	if m := headerRegex.FindStringSubmatch(line); m != nil {
		addHeader(p.current.Headers, m[1], m[2])
		p.lastLine = i + 1
		return 1
	}
	p.inBody = true
	return p.bodyLine(i, raw, line)
}

func (p *fileParser) start(i int, method, target string) int {
	req := p.pending
	p.pending, p.pendingLine = Request{}, 0
	if i < len(p.lines) {
		req.Line, p.lastLine = i+1, i+1
	}
	req.Method = method
	req.URL = httpVersion.ReplaceAllString(target, "")
	req.Headers = map[string]string{}
	p.current = &req
	p.resetBody()
	n := 1
	// Indented lines starting with ? or & continue a long query string.
	for ; i+n < len(p.lines); n++ {
		next := p.lines[i+n]
		t := strings.TrimSpace(next)
		if t == "" || next[0] != ' ' && next[0] != '\t' || t[0] != '?' && t[0] != '&' {
			break
		}
		req.URL += httpVersion.ReplaceAllString(t, "")
	}
	return n
}

// bodyLine keeps body text verbatim. Only where the text cannot belong to the
// body (JSON and form bodies never contain bare comments, directives or
// request lines) are those still interpreted.
func (p *fileParser) bodyLine(i int, raw, line string) int {
	noBody := p.current.Method == "GET" || p.current.Method == "HEAD" || p.current.Method == "OPTIONS"
	empty := !p.hasBody
	structured := p.structuredBody() || (empty && noBody)

	if structured && bodyMethodLine.MatchString(line) || p.startsNextRequest(i) {
		p.finalize()
		return p.step(i)
	}
	if structured && isComment(line) {
		return 1
	}
	if (structured || empty) && strings.HasPrefix(line, "@") && p.current.Method != "GRAPHQL" &&
		(directiveRegex.MatchString(line) || assignRegex.MatchString(line) || envVarRegex.MatchString(line)) {
		return p.directive(i, line)
	}
	p.body = append(p.body, raw)
	if line != "" {
		p.lastLine = i + 1
	}
	p.hasBody = p.hasBody || line != ""
	if p.firstBodyLine == "" && !isComment(line) {
		p.firstBodyLine = line
	}
	return 1
}

// structuredBody reports whether the body so far is JSON or form data.
func (p *fileParser) structuredBody() bool {
	if p.current.Method == "GRAPHQL" || p.current.Method == "MOCKINIT" {
		return false
	}
	for k, v := range p.current.Headers {
		if strings.EqualFold(k, "Content-Type") && strings.Contains(strings.ToLower(v), "x-www-form-urlencoded") {
			return true
		}
	}
	return p.firstBodyLine != "" && jsonStart(p.firstBodyLine)
}

func jsonStart(t string) bool {
	return t[0] == '[' || t[0] == '{' && !strings.HasPrefix(t, "{{")
}

// startsNextRequest recognises a directive block leading to another request
// line, so files that omit the ### separator still split correctly.
func (p *fileParser) startsNextRequest(i int) bool {
	line := strings.TrimSpace(p.lines[i])
	if i == 0 || strings.TrimSpace(p.lines[i-1]) != "" || !(strings.HasPrefix(line, "@") || isComment(line)) {
		return false
	}
	directives := false
	for _, l := range p.lines[i:] {
		t := strings.TrimSpace(l)
		switch {
		case isSeparatorLine(t):
			return false
		case t == "" || isComment(t):
		case t[0] == '@':
			directives = directives || directiveRegex.MatchString(t)
		default:
			return directives && bodyMethodLine.MatchString(t)
		}
	}
	return false
}

func (p *fileParser) finalize() {
	if p.current == nil {
		return
	}
	body, onlyComments := p.body, true
	var code []string
	for _, l := range body {
		if t := strings.TrimSpace(l); isComment(t) {
			continue
		} else if t != "" {
			onlyComments = false
		}
		code = append(code, l)
	}
	if onlyComments {
		body = nil
	} else if p.structuredBody() {
		body = code
	}
	p.current.Body = strings.TrimSpace(strings.Join(body, "\n"))
	p.current.EndLine = p.lastLine
	p.out.Requests = append(p.out.Requests, *p.current)
	p.current = nil
	p.resetBody()
}

func (p *fileParser) resetBody() {
	p.inBody, p.body, p.hasBody, p.firstBodyLine = false, nil, false, ""
}

func (p *fileParser) separator(line string) {
	meta := strings.TrimSpace(strings.TrimSuffix(strings.TrimLeft(line, "#"), "###"))
	matched := false
	for prefix, apply := range map[string]func(string){
		"name:":    func(v string) { p.pending.Name, p.pending.NameLine = v, p.separatorLine },
		"depends:": func(v string) { p.pending.Depends, p.pending.DependsLine = v, p.separatorLine },
		"group:":   p.setGroup,
		"@group":   p.setGroup,
		"tab:":     func(v string) { p.out.DisplayName = unquote(v) },
	} {
		if v, ok := strings.CutPrefix(meta, prefix); ok {
			apply(strings.TrimSpace(strings.TrimPrefix(v, ":")))
			matched = true
		}
	}
	if title := strings.TrimSpace(strings.TrimRight(meta, "#")); title != "" && !matched {
		p.pending.Title = title
	}
}

func (p *fileParser) setGroup(name string) {
	p.pending.Group = name
	for _, g := range p.out.Groups {
		if g == name {
			return
		}
	}
	if name != "" {
		p.out.Groups = append(p.out.Groups, name)
	}
}

func (p *fileParser) directive(i int, line string) int {
	if m := envVarRegex.FindStringSubmatch(line); m != nil {
		if p.out.Environments[m[1]] == nil {
			p.out.Environments[m[1]] = map[string]string{}
		}
		p.out.Environments[m[1]][m[2]] = m[3]
		return 1
	}
	if strings.HasPrefix(line, "@env.") {
		p.report(i, SeverityError, "bad-env", "Write environment values as @env.<environment>.<name> = <value>")
		return 1
	}
	if name, ok := strings.CutPrefix(line, "@tab "); ok {
		p.out.DisplayName = unquote(name)
		return 1
	}
	if directiveRegex.MatchString(line) {
		name, value, _ := strings.Cut(line[1:], " ")
		value = strings.TrimSpace(value)
		// "@auth = x" declares a variable that happens to share a name.
		if !strings.HasPrefix(value, "=") {
			return p.apply(i, name, value)
		}
	}
	if m := globalVarRegex.FindStringSubmatch(line); m != nil {
		p.out.Variables[m[1]] = m[2]
	}
	return 1
}

func (p *fileParser) apply(i int, name, value string) int {
	req := &p.pending
	if p.pendingLine == 0 && name != "mockinit" && name != "group" {
		p.pendingLine = i + 1
	}
	if problem := flowProblem(name, value); problem != "" {
		p.report(i, SeverityError, "bad-"+name, problem)
	}
	switch strings.TrimSpace(name) {
	case "name":
		req.Name, req.NameLine = value, i+1
		if value == "" {
			p.report(i, SeverityError, "empty-name", "@name needs a name")
		}
	case "depends":
		req.Depends, req.DependsLine = value, i+1
		if value == "" {
			p.report(i, SeverityError, "empty-depends", "@depends needs the name of a request")
		}
	case "group":
		p.setGroup(value)
	case "timeout":
		if t, err := parseTimeout(value); err == nil && t > 0 {
			req.Timeout, req.Options.Timeout = t, t
		} else if !strings.Contains(value, "{{") {
			p.report(i, SeverityError, "bad-timeout", "@timeout needs a time such as 5s, 500ms or 2m")
		}
	case "no-history":
		req.NoHistory = true
	case "no-redirect":
		req.Options.NoRedirect = true
	case "no-cookies", "no-cookie-jar":
		req.Options.NoCookies = true
	case "insecure":
		req.Options.Insecure = true
	case "proxy":
		req.Options.Proxy = value
	case "ca":
		req.Options.CA = unquote(value)
	case "cert":
		if parts := tokenize(value); len(parts) > 0 {
			req.Options.Cert, req.Options.Key = parts[0], ""
			if len(parts) > 1 {
				req.Options.Key = parts[1]
			}
		}
	case "proto":
		req.Options.Proto = unquote(value)
	case "auth":
		req.Options.Auth = tokenize(value)
		if problem := authProblem(req.Options.Auth); problem != "" {
			p.report(i, SeverityError, "bad-auth", problem)
		}
	case "retry":
		req.Retry = value
	case "delay":
		req.Delay = value
	case "if":
		req.If = value
	case "skip":
		req.Skip = true
	case "expect":
		req.Expect = append(req.Expect, value)
	case "save":
		req.Save = value
	case "openapi":
		req.OpenAPI = value
	case "mock":
		req.IsMock = true
	case "mockinit":
		p.finalize()
		p.start(len(p.lines), "MOCKINIT", "@mockinit")
		p.current.IsMock = true
	case "load":
		return p.load(i, value)
	}
	return 1
}

// load reads inline "@load k=v" settings, "\" continuations, and the block
// form where "key: value" lines follow a bare @load.
func (p *fileParser) load(i int, value string) int {
	n, block := 1, value == ""
	for strings.HasSuffix(value, "\\") && i+n < len(p.lines) {
		value = strings.TrimSuffix(value, "\\") + " " + strings.TrimSpace(p.lines[i+n])
		n++
	}
	p.checkLoadKeys(i, n, value)
	if config, ok := parseLoadConfigText(value); ok {
		p.pending.LoadConfig = mergeLoadConfig(p.pending.LoadConfig, config)
	} else if p.pending.LoadConfig == nil {
		p.pending.LoadConfig = map[string]any{}
	}
	for ; block && i+n < len(p.lines); n++ {
		line := strings.TrimSpace(p.lines[i+n])
		if isSeparatorLine(line) || strings.HasPrefix(line, "@") || methodRegex.MatchString(line) {
			break
		}
		if line == "" || isComment(line) {
			continue
		}
		config, ok := parseLoadConfigText(line)
		if !ok {
			break
		}
		p.checkLoadKeys(i+n, 1, line)
		p.pending.LoadConfig = mergeLoadConfig(p.pending.LoadConfig, config)
	}
	return n
}

// addHeader joins repeated headers under the first spelling of the name.
func addHeader(headers map[string]string, name, value string) {
	for k, v := range headers {
		if strings.EqualFold(k, name) {
			headers[k] = v + "\n" + value
			return
		}
	}
	headers[name] = value
}

func tokenize(value string) []string {
	out := []string{}
	for _, tok := range authToken.FindAllString(value, -1) {
		if q := strings.IndexAny(tok, `"'`); q >= 0 && len(tok) > q+1 && tok[len(tok)-1] == tok[q] {
			tok = tok[:q] + tok[q+1:len(tok)-1]
		}
		out = append(out, tok)
	}
	return out
}

func unquote(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		return strings.TrimSpace(v[1 : len(v)-1])
	}
	return v
}

func isComment(line string) bool {
	return strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//")
}

func isSeparatorLine(line string) bool {
	return strings.HasPrefix(strings.TrimSpace(line), "###")
}

// extractScript returns the script block starting at line i, or n == 0 when
// that line does not open one.
func extractScript(lines []string, i int) (script string, n int) {
	first := strings.TrimSpace(lines[i])
	if first == "" || first[0] != '<' && first[0] != '>' {
		return "", 0
	}
	rest := strings.TrimSpace(first[1:])
	if rest == "" && (i+1 >= len(lines) || !strings.HasPrefix(strings.TrimSpace(lines[i+1]), "{")) {
		return "", 0
	}
	if rest != "" && rest[0] != '{' || strings.HasPrefix(rest, "{{") {
		return "", 0
	}
	end := i + 1
	for end < len(lines) && !isSeparatorLine(lines[end]) {
		end++
	}
	text := strings.Join(lines[i:end], "\n")
	size := sh.ScriptBlockLength(text)
	script = strings.TrimSpace(text[:size])
	return script, strings.Count(text[:size], "\n") + 1
}

func parseTimeout(s string) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, strconv.ErrSyntax
	}
	if millis, err := strconv.Atoi(s); err == nil {
		return millis, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, err
	}
	return int(d / time.Millisecond), nil
}

func parseLoadConfigText(raw string) (map[string]any, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false
	}

	pairRx := regexp.MustCompile(`([A-Za-z_][\w-]*)\s*(?:=|:)\s*("[^"]*"|'[^']*'|[^\s,]+)`)
	matches := pairRx.FindAllStringSubmatch(raw, -1)
	if len(matches) == 0 {
		return nil, false
	}

	config := make(map[string]any, len(matches))
	for _, match := range matches {
		key := normalizeLoadKey(match[1])
		if key == "" {
			continue
		}
		value := strings.TrimSpace(match[2])
		value = strings.Trim(value, `"'`)
		config[key] = parseLoadValue(key, value)
	}
	if len(config) == 0 {
		return nil, false
	}
	return config, true
}

func normalizeLoadKey(raw string) string {
	key := strings.ToLower(strings.TrimSpace(raw))
	key = strings.ReplaceAll(key, "-", "")
	key = strings.ReplaceAll(key, "_", "")

	switch key {
	case "concurrency", "concurrent", "users", "user", "u":
		return "concurrent"
	case "amount", "requests", "requestcount", "iterations", "count":
		return "iterations"
	case "runtime", "duration", "time":
		return "duration"
	case "delay", "wait", "waittime", "thinktime":
		return "delay"
	case "minwait", "waitmin":
		return "waitMin"
	case "maxwait", "waitmax":
		return "waitMax"
	case "ramp", "rampup":
		return "rampUp"
	case "spawnrate", "r":
		return "spawnRate"
	case "start":
		return "start"
	case "startusers":
		return "startUsers"
	case "max":
		return "max"
	case "maxusers":
		return "maxUsers"
	case "rps", "requestspersecond", "targetrps":
		return "requestsPerSecond"
	case "failureratethreshold", "failurethreshold", "failthreshold", "failrate", "maxfailurerate", "maxfailure", "failpct", "failurepct":
		return "failureRateThreshold"
	case "adaptive", "autobackoff", "autoadjust", "autotune", "backoff", "stablebackoff":
		return "adaptive"
	case "adaptivefailurerate", "adaptivefailrate", "adaptivefailure", "adaptivefailurethreshold", "adaptivethreshold":
		return "adaptiveFailureRate"
	case "adaptivewindow", "window", "windowsec", "windows":
		return "adaptiveWindow"
	case "adaptivestable", "stablesec", "stablefor", "stable":
		return "adaptiveStable"
	case "adaptivecooldown", "cooldown":
		return "adaptiveCooldown"
	case "adaptivebackoffstep", "backoffstep", "backoffusers":
		return "adaptiveBackoffStep"
	default:
		return strings.TrimSpace(raw)
	}
}

func parseLoadValue(key, raw string) any {
	switch key {
	case "concurrent", "iterations", "spawnRate", "start", "startUsers", "max", "maxUsers", "requestsPerSecond", "adaptiveBackoffStep":
		if n, err := strconv.Atoi(raw); err == nil {
			return n
		}
	case "adaptive":
		if b, err := strconv.ParseBool(strings.ToLower(raw)); err == nil {
			return b
		}
	}
	return raw
}

func mergeLoadConfig(base, extra map[string]any) map[string]any {
	if len(extra) == 0 {
		return cloneLoadConfig(base)
	}
	merged := cloneLoadConfig(base)
	if merged == nil {
		merged = map[string]any{}
	}
	for key, value := range extra {
		merged[key] = value
	}
	return merged
}

func cloneLoadConfig(input map[string]any) map[string]any {
	if len(input) == 0 {
		return nil
	}
	out := make(map[string]any, len(input))
	for key, value := range input {
		out[key] = value
	}
	return out
}

// FindRequestsByName returns requests matching the given names
func (p *ParsedHttpFile) FindRequestsByName(names []string) []Request {
	idxs := p.findIndexesByName(names)
	if len(idxs) == 0 {
		return nil
	}
	result := make([]Request, len(idxs))
	for i, idx := range idxs {
		result[i] = p.Requests[idx]
	}
	return result
}

// findIndexesByName returns the indices into p.Requests whose name matches
// (case-insensitively) one of names, in p.Requests order — the same
// matching semantics FindRequestsByName has always had. An empty names
// selects every request. This is used by RunSelected to seed
// requestchain.ResolveOrder with the right starting indices before
// expanding @depends.
func (p *ParsedHttpFile) findIndexesByName(names []string) []int {
	if len(names) == 0 {
		out := make([]int, len(p.Requests))
		for i := range p.Requests {
			out[i] = i
		}
		return out
	}
	nameSet := make(map[string]bool, len(names))
	for _, n := range names {
		nameSet[strings.ToLower(n)] = true
	}
	var out []int
	for i, req := range p.Requests {
		if nameSet[strings.ToLower(req.Name)] {
			out = append(out, i)
		}
	}
	return out
}

// ListRequests returns a summary of all requests
func (p *ParsedHttpFile) ListRequests() []RequestSummary {
	var summaries []RequestSummary
	for i, req := range p.Requests {
		name := req.Name
		if name == "" {
			name = "(unnamed)"
		}
		summaries = append(summaries, RequestSummary{
			Index:  i + 1,
			Name:   name,
			Method: req.Method,
			URL:    req.URL,
			Group:  req.Group,
		})
	}
	return summaries
}

// RequestSummary is a brief description of a request for listing
type RequestSummary struct {
	Index  int
	Name   string
	Method string
	URL    string
	Group  string
}

// ListEnvironments returns all environment names
func (p *ParsedHttpFile) ListEnvironments() []string {
	var envs []string
	for name := range p.Environments {
		envs = append(envs, name)
	}
	sort.Strings(envs)
	return envs
}
