package parsehttp

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"rawrequest/internal/cli"
	sh "rawrequest/internal/scripthelpers"
)

// Block represents a parsed text block corresponding to a request in a .http file.
type Block struct {
	Lines     []string
	StartLine int
	EndLine   int
	Name      string
}

// RequestData holds the structured representation of a request for creation/updates.
type RequestData struct {
	Name       string            `json:"name"`
	Method     string            `json:"method"`
	URL        string            `json:"url"`
	Headers    map[string]string `json:"headers,omitempty"`
	Body       string            `json:"body,omitempty"`
	PreScript  string            `json:"preScript,omitempty"`
	PostScript string            `json:"postScript,omitempty"`
	Group      string            `json:"group,omitempty"`
	Depends    string            `json:"depends,omitempty"`
	Timeout    int               `json:"timeout,omitempty"` // milliseconds
}

// ParseBlocks partitions a .http file content into discrete request blocks.
func ParseBlocks(content string) []Block {
	lines := strings.Split(content, "\n")
	var blocks []Block
	var currentLines []string
	startLine := 0

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)

		// Split on standard separator lines starting with ### (aligning with cli/parser.go)
		if strings.HasPrefix(trimmed, "###") && !strings.HasPrefix(trimmed, "### @group") {
			if len(currentLines) > 0 || i > 0 {
				blocks = append(blocks, Block{
					Lines:     currentLines,
					StartLine: startLine,
					EndLine:   i - 1,
					Name:      parseNameFromBlock(currentLines),
				})
			}
			currentLines = []string{line}
			startLine = i
			continue
		}
		currentLines = append(currentLines, line)
	}

	if len(currentLines) > 0 {
		blocks = append(blocks, Block{
			Lines:     currentLines,
			StartLine: startLine,
			EndLine:   len(lines) - 1,
			Name:      parseNameFromBlock(currentLines),
		})
	}
	return blocks
}

// parseNameFromBlock extracts the request name from a block's lines, supporting commented/uncommented forms.
func parseNameFromBlock(lines []string) string {
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)

		// Handle optional commented directives like '# @name get-users' or '// @name get-users'
		if strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "//") {
			commentContent := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(trimmed, "#"), "//"))
			if strings.HasPrefix(commentContent, "@name ") {
				return strings.TrimSpace(commentContent[6:])
			}
			// Also support older 'name: get-users' format in comments
			if strings.HasPrefix(commentContent, "name:") {
				return strings.TrimSpace(strings.TrimPrefix(commentContent, "name:"))
			}
		}

		if strings.HasPrefix(trimmed, "@name ") {
			return strings.TrimSpace(trimmed[6:])
		}
	}

	if len(lines) > 0 {
		first := strings.TrimSpace(lines[0])
		if strings.HasPrefix(first, "###") {
			meta := strings.TrimPrefix(first, "###")
			meta = strings.TrimSpace(meta)
			if strings.HasPrefix(meta, "name:") {
				return strings.TrimSpace(strings.TrimPrefix(meta, "name:"))
			}
		}
	}
	return ""
}

var (
	requestLine  = regexp.MustCompile(`(?i)^(GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS|TRACE|CONNECT|GRAPHQL|WEBSOCKET|WS|GRPC)\s+\S`)
	scriptStart  = regexp.MustCompile(`^[<>]\s*\{`)
	headerLine   = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+\\s*:")
	continuation = regexp.MustCompile(`^[ \t]+[?&]`)
)

// span is a half-open range of lines.
type span struct{ from, to int }

// layout locates the parts of a request block, so an edit can replace one of
// them and leave every other line exactly as the author wrote it.
type layout struct {
	request   span // request line plus indented query continuations
	headers   span
	pre, post span // script blocks; empty when absent
}

func findLayout(lines []string) (layout, bool) {
	l := layout{request: span{-1, -1}}
	for i := 0; i < len(lines); {
		trimmed := strings.TrimSpace(lines[i])
		if scriptStart.MatchString(trimmed) {
			text := strings.Join(lines[i:], "\n")
			end := i + 1 + strings.Count(text[:sh.ScriptBlockLength(text)], "\n")
			if trimmed[0] == '<' {
				l.pre = span{i, end}
			} else {
				l.post = span{i, end}
			}
			i = end
			continue
		}
		if l.request.from >= 0 || !requestLine.MatchString(trimmed) {
			i++
			continue
		}
		l.request = span{i, i + 1}
		for i++; i < len(lines) && continuation.MatchString(lines[i]); i++ {
			l.request.to = i + 1
		}
		l.headers.from = i
		for ; i < len(lines); i++ {
			t := strings.TrimSpace(lines[i])
			if !headerLine.MatchString(t) && !strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "//") {
				break
			}
		}
		l.headers.to = i
	}
	return l, l.request.from >= 0
}

func directiveLines(req RequestData) []string {
	var out []string
	add := func(name, value string) {
		if value = oneLine(value); value != "" {
			out = append(out, "@"+name+" "+value)
		}
	}
	add("name", req.Name)
	add("group", req.Group)
	add("depends", req.Depends)
	if req.Timeout > 0 {
		add("timeout", strconv.Itoa(req.Timeout))
	}
	return out
}

func headerLines(headers map[string]string) []string {
	names := make([]string, 0, len(headers))
	for k := range headers {
		names = append(names, k)
	}
	sort.Strings(names)
	var out []string
	for _, k := range names {
		for _, v := range strings.Split(headers[k], "\n") { // repeats are joined with \n
			out = append(out, oneLine(k)+": "+oneLine(v))
		}
	}
	return out
}

func scriptLines(marker, script string) []string {
	return append(append([]string{marker + " {"}, strings.Split(sh.CleanScript(script), "\n")...), "}")
}

// oneLine keeps a value from spilling into neighbouring lines of the file.
func oneLine(s string) string {
	return strings.TrimSpace(strings.NewReplacer("\r", "", "\n", " ").Replace(s))
}

// checkText rejects text that would be read back as a new request.
func (req RequestData) checkText() error {
	for field, text := range map[string]string{"body": req.Body, "preScript": req.PreScript, "postScript": req.PostScript} {
		for _, line := range strings.Split(text, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "###") {
				return fmt.Errorf("%s contains a line starting with ###, which separates requests in .http files", field)
			}
		}
	}
	return nil
}

// FormatRequest formats a RequestData struct into a clean .http block string.
func FormatRequest(req RequestData, comments []string) string {
	// The separator must carry a label: the editor only treats "### <label>"
	// as a request boundary.
	label := oneLine(req.Name)
	if label == "" {
		label = oneLine(req.Method + " " + req.URL)
	}
	if label == "" {
		label = "Request"
	}
	lines := append([]string{"### " + label}, comments...)
	lines = append(lines, directiveLines(req)...)
	lines = append(lines, oneLine(strings.ToUpper(req.Method)+" "+req.URL))
	lines = append(lines, headerLines(req.Headers)...)
	if body := strings.TrimSpace(req.Body); body != "" {
		lines = append(lines, "", body)
	}
	if strings.TrimSpace(req.PreScript) != "" {
		lines = append(append(lines, ""), scriptLines("<", req.PreScript)...)
	}
	if strings.TrimSpace(req.PostScript) != "" {
		lines = append(append(lines, ""), scriptLines(">", req.PostScript)...)
	}
	return strings.Join(lines, "\n") + "\n"
}

// updateBlock applies the non-empty fields of req to a request block. Lines
// for anything req does not mention are left untouched.
func updateBlock(lines []string, req RequestData) ([]string, error) {
	existing := cli.ParseHttpFile(strings.Join(lines, "\n")).Requests
	l, ok := findLayout(lines)
	if !ok || len(existing) == 0 {
		return nil, errors.New("the block has no request line")
	}
	if len(existing) > 1 {
		return nil, errors.New("the block holds several requests; separate them with ### lines first")
	}

	edits := map[int][]string{} // replacement text, keyed by the line it goes before
	drop := make([]bool, len(lines))
	remove := func(s span) {
		for i := s.from; i < s.to; i++ {
			drop[i] = true
		}
	}

	for _, directive := range directiveLines(req) {
		name, _, _ := strings.Cut(directive, " ")
		at := -1
		for i, line := range lines[:l.request.from] {
			t := strings.TrimSpace(line)
			if name == "@name" {
				t = strings.TrimSpace(strings.TrimLeft(t, "#/")) // "# @name x" is valid
			}
			if strings.HasPrefix(t, name+" ") && !(i >= l.pre.from && i < l.pre.to) {
				at = i
			}
		}
		if at < 0 {
			at = l.request.from
		} else {
			drop[at] = true
			if i := strings.Index(lines[at], name); i > 0 {
				directive = lines[at][:i] + directive
			}
		}
		edits[at] = append(edits[at], directive)
	}
	if req.Name != "" && strings.TrimSpace(strings.TrimLeft(lines[0], "#")) == existing[0].Name && existing[0].Name != "" {
		drop[0] = true
		edits[0] = append(edits[0], "### "+oneLine(req.Name))
	}

	if req.Method != "" || req.URL != "" {
		method, target := strings.ToUpper(req.Method), req.URL
		if method == "" {
			method = existing[0].Method
		}
		if target == "" {
			target = existing[0].URL
		}
		remove(l.request)
		edits[l.request.from] = append(edits[l.request.from], oneLine(method+" "+target))
	}
	if req.Headers != nil {
		for i := l.headers.from; i < l.headers.to; i++ {
			drop[i] = headerLine.MatchString(strings.TrimSpace(lines[i]))
		}
		edits[l.headers.from] = append(edits[l.headers.from], headerLines(req.Headers)...)
	}
	end := len(lines)
	for end > l.headers.to && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	if body := strings.TrimSpace(req.Body); body != "" {
		for i := l.headers.to; i < end; i++ {
			if !(i >= l.pre.from && i < l.pre.to) && !(i >= l.post.from && i < l.post.to) {
				drop[i] = true
			}
		}
		edits[l.headers.to] = append(edits[l.headers.to], "", body)
		if l.pre.from >= l.headers.to || l.post.from >= l.headers.to {
			edits[l.headers.to] = append(edits[l.headers.to], "")
		}
	}
	for _, s := range []struct {
		marker, text string
		at           span
	}{{"<", req.PreScript, l.pre}, {">", req.PostScript, l.post}} {
		if strings.TrimSpace(s.text) == "" {
			continue
		}
		if s.at.to > 0 {
			remove(s.at)
			edits[s.at.from] = append(edits[s.at.from], scriptLines(s.marker, s.text)...)
		} else {
			edits[end] = append(append(edits[end], ""), scriptLines(s.marker, s.text)...)
		}
	}

	var out []string
	for i := 0; i <= len(lines); i++ {
		out = append(out, edits[i]...)
		if i < len(lines) && !drop[i] {
			out = append(out, lines[i])
		}
	}
	return out, nil
}

// Files is where .http files are read and written, so that a host can keep
// edits inside one folder.
type Files interface {
	ReadFile(path string) ([]byte, error)
	WriteFile(path string, data []byte, mode os.FileMode) error
}

// Disk is Files without restrictions.
type Disk struct{}

func (Disk) ReadFile(path string) ([]byte, error) { return os.ReadFile(path) }
func (Disk) WriteFile(path string, data []byte, mode os.FileMode) error {
	return os.WriteFile(path, data, mode)
}

// editFile rewrites a file through edit, keeping its line-ending style.
func editFile(files Files, filePath string, edit func(content string) (string, error)) error {
	data, err := files.ReadFile(filePath)
	if err != nil {
		return err
	}
	content := string(data)
	crlf := strings.Contains(content, "\r\n")
	if content, err = edit(strings.ReplaceAll(content, "\r\n", "\n")); err != nil {
		return err
	}
	if crlf {
		content = strings.ReplaceAll(content, "\n", "\r\n")
	}
	return files.WriteFile(filePath, []byte(content), 0o644)
}

func updateContent(content, name string, req RequestData) (updated string, found bool, err error) {
	for _, block := range ParseBlocks(content) {
		if name == "" || !strings.EqualFold(block.Name, name) {
			continue
		}
		newBlock, err := updateBlock(block.Lines, req)
		if err != nil {
			return "", true, err
		}
		lines := strings.Split(content, "\n")
		out := append(append(append([]string{}, lines[:block.StartLine]...), newBlock...), lines[block.EndLine+1:]...)
		return strings.Join(out, "\n"), true, nil
	}
	return content, false, nil
}

// WriteRequestToFile appends a new request or updates an existing one in a .http file.
func WriteRequestToFile(files Files, filePath string, req RequestData) error {
	if err := req.checkText(); err != nil {
		return err
	}
	if _, err := files.ReadFile(filePath); errors.Is(err, fs.ErrNotExist) {
		return files.WriteFile(filePath, []byte(FormatRequest(req, nil)), 0o644)
	}
	return editFile(files, filePath, func(content string) (string, error) {
		updated, found, err := updateContent(content, req.Name, req)
		if found || err != nil {
			return updated, err
		}
		if content = strings.TrimRight(content, "\n"); content != "" {
			content += "\n\n"
		}
		return content + FormatRequest(req, nil), nil
	})
}

// UpdateRequestInFile updates an existing request in a .http file by name.
func UpdateRequestInFile(files Files, filePath string, name string, req RequestData) error {
	if err := req.checkText(); err != nil {
		return err
	}
	return editFile(files, filePath, func(content string) (string, error) {
		updated, found, err := updateContent(content, name, req)
		if err == nil && !found {
			err = fmt.Errorf("request with name '%s' not found in file", name)
		}
		return updated, err
	})
}

// SaveVariableInFile adds or updates a variable definition in a .http file.
func SaveVariableInFile(files Files, filePath string, key string, value string, environment string) error {
	value = oneLine(value)
	contentBytes, err := files.ReadFile(filePath)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		var varLine string
		if environment != "" {
			varLine = fmt.Sprintf("@env.%s.%s = %s\n", environment, key, value)
		} else {
			varLine = fmt.Sprintf("@%s = %s\n", key, value)
		}
		return files.WriteFile(filePath, []byte(varLine), 0644)
	}

	content := string(contentBytes)
	lines := strings.Split(content, "\n")

	var targetPrefix string
	var newline string
	if environment != "" {
		targetPrefix = fmt.Sprintf("@env.%s.%s", environment, key)
		newline = fmt.Sprintf("@env.%s.%s = %s", environment, key, value)
	} else {
		targetPrefix = fmt.Sprintf("@%s", key)
		newline = fmt.Sprintf("@%s = %s", key, value)
	}

	targetIdx := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, targetPrefix) {
			rest := strings.TrimPrefix(trimmed, targetPrefix)
			rest = strings.TrimSpace(rest)
			if rest == "" || strings.HasPrefix(rest, "=") {
				targetIdx = i
				break
			}
		}
	}

	if targetIdx != -1 {
		lines[targetIdx] = newline
		return files.WriteFile(filePath, []byte(strings.Join(lines, "\n")), 0644)
	}

	lastVarIdx := findLastVariableLine(lines)

	var newLines []string
	if lastVarIdx != -1 {
		newLines = append(newLines, lines[:lastVarIdx+1]...)
		newLines = append(newLines, newline)
		newLines = append(newLines, lines[lastVarIdx+1:]...)
	} else {
		newLines = append(newLines, newline)
		if len(lines) > 0 && strings.TrimSpace(lines[0]) != "" {
			newLines = append(newLines, "")
		}
		newLines = append(newLines, lines...)
	}

	return files.WriteFile(filePath, []byte(strings.Join(newLines, "\n")), 0644)
}

func findLastVariableLine(lines []string) int {
	lastIdx := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "@") {
			// Exclude request directives from variables block
			if strings.HasPrefix(trimmed, "@name") ||
				strings.HasPrefix(trimmed, "@depends") ||
				strings.HasPrefix(trimmed, "@timeout") {
				break
			}
			lastIdx = i
		} else if !strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, "//") {
			break
		}
	}
	return lastIdx
}
