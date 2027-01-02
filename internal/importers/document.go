// Package importers converts collections from other API clients into .http
// files. Every format is first read into a document, so all of them share the
// same rules for names, auth, bodies and scripts.
package importers

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// ImportResult is what an import produced. Warnings name everything that
// could not be carried over.
type ImportResult struct {
	Files    []ImportedFile
	Warnings []string
}

type ImportedFile struct {
	Name    string
	Content string
}

type pair struct{ Key, Value string }

type environment struct {
	Name string
	Vars []pair
}

type request struct {
	Name, Group string
	Method, URL string
	Headers     []pair
	Body        string
	Auth        []string // tokens of the @auth directive
	Directives  []string
	Comments    []string
	Pre, Post   []string // scripts, outermost first
	// Operation identifies the OpenAPI operation a request was generated
	// from ("GET /pets/{id} getPet"). It is written as a comment that
	// "import --sync" finds again after the request has been edited.
	Operation string
}

func (r *request) header(name string) string {
	for _, h := range r.Headers {
		if strings.EqualFold(h.Key, name) {
			return h.Value
		}
	}
	return ""
}

func (r *request) defaultHeader(name, value string) {
	if r.header(name) == "" {
		r.Headers = append(r.Headers, pair{name, value})
	}
}

type document struct {
	Source   string // e.g. "Postman"
	Title    string
	Vars     []pair
	Envs     []environment
	Requests []request

	warnings []string
	names    map[string]bool
}

func (d *document) warn(format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	for _, w := range d.warnings {
		if w == message {
			return
		}
	}
	d.warnings = append(d.warnings, message)
}

func (d *document) result() *ImportResult {
	d.checkCredentials()
	return &ImportResult{Files: []ImportedFile{{Name: fileName(d.Title) + ".http", Content: d.render()}}, Warnings: d.warnings}
}

// checkCredentials points out secrets that ended up in the file as text.
func (d *document) checkCredentials() {
	for _, r := range d.Requests {
		for i, token := range r.Auth {
			value := token
			if key, v, ok := strings.Cut(token, "="); ok && (r.Auth[0] == "oauth2" || r.Auth[0] == "aws") {
				if !strings.Contains(key, "secret") && key != "password" {
					continue
				}
				value = v
			} else if i == 0 || i != secretPosition[r.Auth[0]] {
				continue
			}
			if value != "" && !strings.Contains(value, "{{") {
				d.warn("%q has its credentials in the file. Consider moving them to Secrets before you share or commit it.", r.Name)
			}
		}
	}
}

var secretPosition = map[string]int{"basic": 2, "digest": 2, "bearer": 1, "apikey": 2}

func (d *document) render() string {
	var sb strings.Builder
	title := strings.TrimSpace(strings.Join(strings.Fields(d.Title), " "))
	fmt.Fprintf(&sb, "# Imported from %s: %s\n", d.Source, title)
	if len(d.Vars) > 0 {
		sb.WriteString("\n")
	}
	for _, v := range d.Vars {
		fmt.Fprintf(&sb, "@%s = %s\n", d.variableName(v.Key), d.oneLine(v.Key, v.Value))
	}
	for _, env := range d.Envs {
		sb.WriteString("\n")
		for _, v := range env.Vars {
			fmt.Fprintf(&sb, "@env.%s.%s %s\n", environmentName(env.Name), d.variableName(v.Key), d.oneLine(v.Key, v.Value))
		}
	}
	d.names = map[string]bool{}
	group := ""
	for _, r := range d.Requests {
		if r.Group != group && r.Group != "" {
			fmt.Fprintf(&sb, "\n# Folder: %s\n", r.Group)
		}
		group = r.Group
		d.renderRequest(&sb, r)
	}
	return sb.String()
}

func (d *document) renderRequest(sb *strings.Builder, r request) {
	name := d.uniqueName(r.Name)
	fmt.Fprintf(sb, "\n### %s\n", name)
	if r.Operation != "" {
		sb.WriteString(operationMarker + r.Operation + "\n")
	}
	for _, comment := range r.Comments {
		for _, line := range strings.Split(strings.TrimSpace(comment), "\n") {
			// "# @name" would be read as a directive.
			sb.WriteString(strings.TrimRight("# "+strings.TrimLeft(strings.TrimSpace(line), "@#"), " ") + "\n")
		}
	}
	if name != "" {
		fmt.Fprintf(sb, "@name %s\n", name)
	}
	if r.Group != "" {
		fmt.Fprintf(sb, "@group %s\n", r.Group)
	}
	for _, directive := range r.Directives {
		sb.WriteString(directive + "\n")
	}
	if len(r.Auth) > 0 {
		quoted := make([]string, len(r.Auth))
		for i, token := range r.Auth {
			quoted[i] = d.quote(token)
		}
		fmt.Fprintf(sb, "@auth %s\n", strings.Join(quoted, " "))
	}
	if script := joinScripts(r.Pre); script != "" {
		fmt.Fprintf(sb, "< {\n%s\n}\n", script)
	}
	method := strings.ToUpper(strings.TrimSpace(r.Method))
	if method == "" {
		method = "GET"
	}
	fmt.Fprintf(sb, "%s %s\n", method, strings.Join(strings.Fields(r.URL), "%20"))
	for _, h := range r.Headers {
		if key := strings.TrimSpace(h.Key); key != "" {
			fmt.Fprintf(sb, "%s: %s\n", key, d.oneLine(key, h.Value))
		}
	}
	if body := strings.Trim(strings.ReplaceAll(r.Body, "\r\n", "\n"), "\n"); strings.TrimSpace(body) != "" {
		lines := strings.Split(body, "\n")
		for i, line := range lines {
			if strings.HasPrefix(strings.TrimSpace(line), "###") {
				lines[i] = `\` + line
				d.warn("The body of %q has a line starting with ###, which separates requests. A backslash was added in front of it.", name)
			}
		}
		fmt.Fprintf(sb, "\n%s\n", strings.Join(lines, "\n"))
	}
	if script := joinScripts(r.Post); script != "" {
		fmt.Fprintf(sb, "\n> {\n%s\n}\n", script)
	}
	for _, call := range []string{"pm.sendRequest", "bru.sendRequest", "bru.runRequest"} {
		if strings.Contains(joinScripts(r.Pre)+joinScripts(r.Post), call+"(") {
			d.warn("%q calls %s, which is not supported. Use @depends to run another request first.", name, call)
		}
	}
}

func joinScripts(scripts []string) string {
	var kept []string
	for _, s := range scripts {
		if s = strings.Trim(strings.ReplaceAll(s, "\r\n", "\n"), "\n"); strings.TrimSpace(s) != "" {
			kept = append(kept, s)
		}
	}
	return strings.Join(kept, "\n\n")
}

// uniqueName keeps names usable for @depends: one line, no commas, no
// duplicates.
func (d *document) uniqueName(name string) string {
	name = strings.Join(strings.Fields(strings.ReplaceAll(name, ",", " ")), " ")
	if name == "" {
		return ""
	}
	unique := name
	for i := 2; d.names[strings.ToLower(unique)]; i++ {
		unique = fmt.Sprintf("%s %d", name, i)
	}
	d.names[strings.ToLower(unique)] = true
	return unique
}

func (d *document) oneLine(key, value string) string {
	if strings.ContainsAny(value, "\r\n") {
		d.warn("%q has several lines; they were joined into one.", key)
		value = strings.Join(strings.Fields(value), " ")
	}
	return strings.TrimSpace(value)
}

var plainToken = regexp.MustCompile(`^(?:\{\{[^}]*\}\}|[^\s"'])+$`)

// quote writes one @auth token. key="value" keeps its key outside the quotes.
func (d *document) quote(token string) string {
	if plainToken.MatchString(token) {
		return token
	}
	prefix := ""
	if m := regexp.MustCompile(`^[a-z][a-z0-9_]*=`).FindString(token); m != "" {
		prefix, token = m, token[len(m):]
	}
	switch {
	case !strings.Contains(token, `"`):
		return prefix + `"` + token + `"`
	case !strings.Contains(token, "'"):
		return prefix + "'" + token + "'"
	}
	d.warn("A credential contains both kinds of quotes and must be entered again, preferably as a secret.")
	return prefix + "{{credential}}"
}

var (
	invalidVariable    = regexp.MustCompile(`[^\w.-]+`)
	invalidEnvironment = regexp.MustCompile(`[^\w-]+`)
	unsafeFileName     = regexp.MustCompile(`[/\\:*?"<>|\x00-\x1f]+`)
)

func (d *document) variableName(key string) string {
	clean := strings.Trim(invalidVariable.ReplaceAllString(key, "_"), "_")
	if clean != key {
		d.warn("Variable %q was renamed to %q. Update its uses.", key, clean)
	}
	return clean
}

func environmentName(name string) string {
	if clean := strings.Trim(invalidEnvironment.ReplaceAllString(name, "-"), "-"); clean != "" {
		return clean
	}
	return "default"
}

func fileName(title string) string {
	clean := strings.Trim(unsafeFileName.ReplaceAllString(title, "-"), " .-")
	if clean == "" {
		return "imported"
	}
	return clean
}

// addSecret declares a variable whose value the source did not include, or
// marked as secret, as a reference to the vault.
func (d *document) addSecret(env *environment, key string) {
	env.Vars = append(env.Vars, pair{key, "{{secret:" + key + "}}"})
	d.warn("Add the secret %q for environment %q in Secrets. Its value was not written to the file.", key, environmentName(env.Name))
}

const boundary = "----RawRequestBoundary"

type formPart struct {
	Name, Value, File, ContentType string
}

func (r *request) setMultipart(parts []formPart) {
	var sb strings.Builder
	for _, p := range parts {
		fmt.Fprintf(&sb, "--%s\nContent-Disposition: form-data; name=\"%s\"", boundary, p.Name)
		if p.File != "" {
			fmt.Fprintf(&sb, "; filename=\"%s\"", p.File[strings.LastIndexAny(p.File, `/\`)+1:])
		}
		sb.WriteString("\n")
		if p.ContentType != "" {
			fmt.Fprintf(&sb, "Content-Type: %s\n", p.ContentType)
		}
		sb.WriteString("\n")
		if p.File != "" {
			sb.WriteString("< " + p.File + "\n")
		} else {
			sb.WriteString(p.Value + "\n")
		}
	}
	sb.WriteString("--" + boundary + "--")
	r.setHeader("Content-Type", "multipart/form-data; boundary="+boundary)
	r.Body = sb.String()
}

func (r *request) setHeader(name, value string) {
	kept := r.Headers[:0]
	for _, h := range r.Headers {
		if !strings.EqualFold(h.Key, name) {
			kept = append(kept, h)
		}
	}
	r.Headers = append(kept, pair{name, value})
}

func (r *request) setForm(fields []pair) {
	parts := make([]string, len(fields))
	for i, f := range fields {
		parts[i] = escapeQuery(f.Key) + "=" + escapeQuery(f.Value)
	}
	r.setHeader("Content-Type", "application/x-www-form-urlencoded")
	r.Body = strings.Join(parts, "&")
}

func (r *request) setGraphQL(query, variables string) {
	r.Method = "GRAPHQL"
	r.Body = strings.TrimSpace(query)
	if v := strings.TrimSpace(variables); v != "" && v != "{}" {
		r.Body += "\n\n" + v
	}
}

// addQuery appends parameters that the URL does not contain yet.
func (r *request) addQuery(params []pair) {
	base, fragment, hasFragment := strings.Cut(r.URL, "#")
	for _, p := range params {
		part := escapeQuery(p.Key) + "=" + escapeQuery(p.Value)
		if strings.Contains(base, "?"+part) || strings.Contains(base, "&"+part) || strings.Contains(base, p.Key+"="+p.Value) {
			continue
		}
		separator := "?"
		if strings.Contains(base, "?") {
			separator = "&"
		}
		base += separator + part
	}
	if hasFragment {
		base += "#" + fragment
	}
	r.URL = base
}

var pathParameter = regexp.MustCompile(`/:([A-Za-z_][\w-]*)`)

// setPathParams replaces ":id" segments. Those without a value become
// variables, so sending explains what is missing.
func (r *request) setPathParams(values map[string]string) {
	path, query, hasQuery := strings.Cut(r.URL, "?")
	path = pathParameter.ReplaceAllStringFunc(path, func(segment string) string {
		name := segment[2:]
		value, known := values[name]
		if !known {
			return segment
		}
		if value == "" {
			value = "{{" + name + "}}"
		}
		return "/" + value
	})
	if hasQuery {
		path += "?" + query
	}
	r.URL = path
}

var placeholder = regexp.MustCompile(`\{\{[^}]*\}\}`)

// escapeQuery percent-encodes text but leaves {{placeholders}} alone.
func escapeQuery(text string) string {
	var sb strings.Builder
	last := 0
	for _, at := range placeholder.FindAllStringIndex(text, -1) {
		sb.WriteString(percentEncode(text[last:at[0]]) + text[at[0]:at[1]])
		last = at[1]
	}
	return sb.String() + percentEncode(text[last:])
}

func percentEncode(text string) string {
	var sb strings.Builder
	for i := 0; i < len(text); i++ {
		c := text[i]
		// Existing escapes such as %20 are kept.
		if c == '%' && i+2 < len(text) && isHex(text[i+1]) && isHex(text[i+2]) ||
			c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-_.~:/,@$!*()[]", c) >= 0 {
			sb.WriteByte(c)
		} else {
			fmt.Fprintf(&sb, "%%%02X", c)
		}
	}
	return sb.String()
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
