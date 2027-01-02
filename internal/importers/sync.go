package importers

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	sh "rawrequest/internal/scripthelpers"
)

// Requests generated from an OpenAPI document carry a comment such as
//
//	# @operation GET /pets/{petId} getPet
//
// directly below their "###" line: the method, the path template as the
// document spells it and, when the operation has one, its operationId. The
// parser reads it as a plain comment. SyncOpenAPI uses it to find a request
// again after its name, URL, headers, body or scripts were edited.
const (
	operationMarker = "# @operation "
	removedNote     = "# Removed from the OpenAPI document on "
)

var (
	markerLine    = regexp.MustCompile(`^(?:#|//)\s*@operation\s+([A-Za-z]+)\s+(\S+)(?:\s+(.*\S))?\s*$`)
	syncMethod    = regexp.MustCompile(`(?i)^(GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS|TRACE|CONNECT|GRAPHQL|WEBSOCKET|WS|GRPC)\s+(.+)$`)
	requestLine   = regexp.MustCompile(`^(\s*)(\S+)(\s+)(.*?)(\s+HTTP/\d(?:\.\d)?)?(\s*)$`)
	nameDirective = regexp.MustCompile(`^(?:(?:#|//)\s*)?@name\s+(.*\S)`)
	separatorName = regexp.MustCompile(`^#{3,}\s*name:\s*(.*\S)`)
	urlOrigin     = regexp.MustCompile(`^(?:\{\{[^}]*\}\}|[A-Za-z][A-Za-z0-9+.-]*://[^/?#]*)`)
	extraBase     = regexp.MustCompile(`^baseUrl\d+$`)
)

// operationKey is the part of the marker that identifies an operation.
func operationKey(method, path string) string {
	return strings.ToUpper(method) + " " + strings.Join(strings.Fields(path), "%20")
}

// urlPath writes a path template the way request lines do.
func urlPath(path string) string {
	return strings.NewReplacer("{", "{{", "}", "}}").Replace(path)
}

// SyncOptions controls SyncOpenAPI.
type SyncOptions struct {
	// Now dates the "Removed from the OpenAPI document" comment. The zero
	// value means the current time.
	Now time.Time
}

// SyncChange is one request that a sync added, changed or reported.
type SyncChange struct {
	Operation string // "GET /pets/{petId}"
	File      string // relative to the synced folder, with forward slashes
	Detail    string
}

// SyncedFile is a file whose content a sync changes. Original is what was
// read, so the writer can tell whether the file changed in the meantime.
type SyncedFile struct {
	Name     string // relative to the synced folder, with forward slashes
	Content  string
	Original string
	Created  bool
}

// SyncResult describes what bringing a folder up to date with an OpenAPI
// document changes. Nothing has been written: Files holds the new contents.
type SyncResult struct {
	Title     string
	Added     []SyncChange // operations new in the document
	Updated   []SyncChange // requests whose request line was changed
	Removed   []SyncChange // requests whose operation left the document
	Marked    []SyncChange // requests from an older import that got a marker
	Unchanged int
	Files     []SyncedFile
	Warnings  []string
}

type syncBlock struct {
	file    *syncFile
	lines   []string // starts with the "###" line; line endings are kept
	marker  int      // index of the marker line, or -1
	key, id string   // from the marker
	request int      // index of the request line, or -1
	removed int      // index of the "Removed from" comment, or -1
	matched bool
}

type syncFile struct {
	name     string
	original string
	eol      string
	preamble []string
	blocks   []*syncBlock
	appendix strings.Builder
	names    map[string]bool
	created  bool
}

// SyncOpenAPI compares the .http files under dir with the OpenAPI document at
// specPath. Requests are matched by their "# @operation" comment. Operations
// new in the document are appended, a changed method or path updates only the
// request line, and a request whose operation is gone is kept and marked with
// a comment. Everything else in the files is left exactly as it is.
func SyncOpenAPI(specPath, dir string, opts SyncOptions) (*SyncResult, error) {
	format, data, err := detect(specPath)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(specPath), err)
	}
	if format != "openapi" {
		return nil, fmt.Errorf("%s: --sync works with OpenAPI documents only (this is a %s export)", filepath.Base(specPath), format)
	}
	root, _ := decode(data)
	doc := readOpenAPI(root)
	doc.checkCredentials()
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	files, err := readSyncFiles(dir)
	if err != nil {
		return nil, err
	}
	s := &syncer{doc: doc, files: files, out: &SyncResult{Title: doc.Title}, date: opts.Now.Format("2006-01-02")}
	s.run()
	for _, f := range s.files {
		if content := f.content(); content != f.original || f.created {
			s.out.Files = append(s.out.Files, SyncedFile{Name: f.name, Content: content, Original: f.original, Created: f.created})
		}
	}
	s.out.Warnings = append(s.out.Warnings, doc.warnings...)
	return s.out, nil
}

type syncer struct {
	doc   *document
	files []*syncFile
	out   *SyncResult
	date  string
}

func (s *syncer) run() {
	layoutName := fileName(s.doc.Title) + ".http"
	inSpec := map[string]bool{}
	for _, r := range s.doc.Requests {
		key, _ := splitOperation(r.Operation)
		inSpec[key] = true
	}
	byKey := map[string][]*syncBlock{}
	var marked []*syncBlock
	for _, f := range s.files {
		for _, b := range f.blocks {
			if b.marker >= 0 {
				byKey[b.key] = append(byKey[b.key], b)
				marked = append(marked, b)
			}
		}
	}

	var added []request
	groupFiles := map[string]map[*syncFile]int{} // where each group's requests live
	perFile := map[*syncFile]int{}
	place := func(r request, blocks []*syncBlock) {
		for _, b := range blocks {
			b.matched = true
			if groupFiles[r.Group] == nil {
				groupFiles[r.Group] = map[*syncFile]int{}
			}
			groupFiles[r.Group][b.file]++
			perFile[b.file]++
		}
	}
	for _, r := range s.doc.Requests {
		key, id := splitOperation(r.Operation)
		if blocks := byKey[key]; len(blocks) > 0 {
			place(r, blocks)
			restored := false
			for _, b := range blocks {
				if b.removed >= 0 {
					b.deleteLine(b.removed)
					restored = true
					s.out.Updated = append(s.out.Updated, SyncChange{Operation: key, File: b.file.name, Detail: "back in the document; the removal comment was deleted"})
				}
			}
			if !restored {
				s.out.Unchanged++
			}
			continue
		}
		if moved := movedBlocks(marked, id, inSpec); len(moved) > 0 {
			place(r, moved)
			for _, b := range moved {
				s.update(b, r)
			}
			continue
		}
		if b := s.unmarked(r); b != nil {
			b.insertLine(1, operationMarker+r.Operation)
			b.key, b.id = key, id
			place(r, []*syncBlock{b})
			s.out.Marked = append(s.out.Marked, SyncChange{Operation: key, File: b.file.name})
			s.out.Unchanged++
			continue
		}
		added = append(added, r)
	}

	for _, b := range marked {
		if b.matched {
			continue
		}
		detail := "already marked as removed"
		if b.removed < 0 {
			b.insertLine(b.marker+1, removedNote+s.date)
			detail = ""
		}
		s.out.Removed = append(s.out.Removed, SyncChange{Operation: b.key, File: b.file.name, Detail: detail})
	}

	if len(added) == 0 {
		return
	}
	primary := s.primary(layoutName, perFile)
	if primary == nil { // nothing to add to: this is a first import
		f := &syncFile{name: layoutName, created: true, eol: "\n"}
		f.appendix.WriteString(s.doc.render())
		s.files = append(s.files, f)
		for _, r := range added {
			key, _ := splitOperation(r.Operation)
			s.out.Added = append(s.out.Added, SyncChange{Operation: key, File: f.name})
		}
		return
	}
	for _, r := range added {
		target := most(groupFiles[r.Group])
		if target == nil {
			target = primary
		}
		s.add(target, r)
	}
}

func splitOperation(operation string) (key, id string) {
	parts := strings.SplitN(operation, " ", 3)
	if len(parts) < 2 {
		return operation, ""
	}
	if len(parts) == 3 {
		id = parts[2]
	}
	return parts[0] + " " + parts[1], id
}

// movedBlocks finds the requests of an operation whose method or path changed:
// they carry its operationId under a method and path the document no longer
// has.
func movedBlocks(marked []*syncBlock, id string, inSpec map[string]bool) []*syncBlock {
	if id == "" {
		return nil
	}
	var moved []*syncBlock
	for _, b := range marked {
		if b.id == id && !b.matched && !inSpec[b.key] {
			moved = append(moved, b)
		}
	}
	return moved
}

// unmarked finds a request from an import made before markers existed: no
// marker, and a request line with the operation's method and path.
func (s *syncer) unmarked(r request) *syncBlock {
	key, _ := splitOperation(r.Operation)
	method, path, _ := strings.Cut(key, " ")
	want := strings.TrimSuffix(urlPath(path), "/")
	for _, f := range s.files {
		for _, b := range f.blocks {
			if b.marker >= 0 || b.request < 0 {
				continue
			}
			m := requestLine.FindStringSubmatch(strings.TrimRight(b.lines[b.request], "\r"))
			if m == nil || !strings.EqualFold(m[2], method) {
				continue
			}
			target := m[4]
			if cut := strings.IndexAny(target, "?#"); cut >= 0 {
				target = target[:cut]
			}
			origin := urlOrigin.FindString(target)
			if origin == "" {
				continue
			}
			if strings.TrimSuffix(target[len(origin):], "/") == want {
				return b
			}
		}
	}
	return nil
}

// update rewrites the marker and the request line of a request whose
// operation now has another method or path.
func (s *syncer) update(b *syncBlock, r request) {
	key, _ := splitOperation(r.Operation)
	change := SyncChange{Operation: key, File: b.file.name, Detail: "was " + b.key}
	_, oldPath, _ := strings.Cut(b.key, " ")
	_, newPath, _ := strings.Cut(key, " ")
	if b.removed >= 0 {
		b.deleteLine(b.removed)
	}
	b.setLine(b.marker, operationMarker+r.Operation)
	fresh := strings.ToUpper(r.Method) + " " + strings.Join(strings.Fields(r.URL), "%20")
	if b.request < 0 {
		s.doc.warn("%s in %s has no request line to update; it should now be: %s", b.key, b.file.name, fresh)
	} else if m := requestLine.FindStringSubmatch(strings.TrimRight(b.lines[b.request], "\r")); m != nil {
		head, tail := m[4], ""
		if cut := strings.IndexAny(head, "?#"); cut >= 0 {
			head, tail = head[:cut], head[cut:]
		}
		if old := urlPath(oldPath); strings.HasSuffix(head, old) {
			b.setLine(b.request, m[1]+strings.ToUpper(r.Method)+m[3]+strings.TrimSuffix(head, old)+urlPath(newPath)+tail+m[5]+m[6])
		} else {
			s.doc.warn("The request line of %s in %s no longer had the path %s, so it was replaced. It was: %s", key, b.file.name, oldPath, strings.TrimSpace(m[0]))
			b.setLine(b.request, m[1]+fresh+m[5]+m[6])
		}
	}
	s.declare(b.file, r)
	s.out.Updated = append(s.out.Updated, change)
}

// primary is the file that receives operations of a group with no requests
// yet: the one a plain import writes, or else the one with most of the
// document's requests.
func (s *syncer) primary(layoutName string, perFile map[*syncFile]int) *syncFile {
	for _, f := range s.files {
		if strings.EqualFold(f.name, layoutName) {
			return f
		}
	}
	return most(perFile)
}

// most returns the file with the highest count; the first by name on a tie.
func most(counts map[*syncFile]int) *syncFile {
	var best *syncFile
	for f, n := range counts {
		if best == nil || n > counts[best] || n == counts[best] && f.name < best.name {
			best = f
		}
	}
	return best
}

// add appends a new operation's request to a file.
func (s *syncer) add(f *syncFile, r request) {
	key, _ := splitOperation(r.Operation)
	s.doc.names = f.names // keeps @name unique within the file
	var sb strings.Builder
	s.doc.renderRequest(&sb, r)
	f.appendix.WriteString(sb.String())
	s.declare(f, r)
	s.out.Added = append(s.out.Added, SyncChange{Operation: key, File: f.name})
}

// declare adds the variables a request's URL uses and the file lacks.
func (s *syncer) declare(f *syncFile, r request) {
	for _, use := range placeholder.FindAllString(r.URL, -1) {
		name := strings.TrimSpace(use[2 : len(use)-2])
		for _, v := range s.doc.Vars {
			if v.Key != name {
				continue
			}
			clean := s.doc.variableName(v.Key)
			value := s.doc.oneLine(v.Key, v.Value)
			existing, defined := f.variable(clean)
			switch {
			case !defined:
				f.addVariable(fmt.Sprintf("@%s = %s", clean, value))
			case extraBase.MatchString(clean) && existing != value:
				s.doc.warn("%s uses {{%s}}, which %s already sets to %s. The document's server for it is %s.", r.Operation, clean, f.name, existing, value)
			}
			break
		}
	}
}

func readSyncFiles(dir string) ([]*syncFile, error) {
	var files []*syncFile
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if path == dir && os.IsNotExist(err) {
				return filepath.SkipAll // a first import creates the folder
			}
			return err
		}
		name := entry.Name()
		if entry.IsDir() {
			if path != dir && (strings.HasPrefix(name, ".") || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.EqualFold(filepath.Ext(name), ".http") || !entry.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		files = append(files, parseSyncFile(filepath.ToSlash(rel), string(data)))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", dir, err)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })
	return files, nil
}

func parseSyncFile(name, content string) *syncFile {
	f := &syncFile{name: name, original: content, eol: "\n", names: map[string]bool{}}
	if strings.Contains(content, "\r\n") {
		f.eol = "\r\n"
	}
	var current *syncBlock
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "###") {
			current = &syncBlock{file: f}
			f.blocks = append(f.blocks, current)
		}
		if current == nil {
			f.preamble = append(f.preamble, line)
		} else {
			current.lines = append(current.lines, line)
		}
	}
	for _, b := range f.blocks {
		b.scan()
	}
	return f
}

// scan reads the part of a block above its request line the way the parser
// does: blank lines, comments, directives and pre-request scripts.
func (b *syncBlock) scan() {
	b.marker, b.request, b.removed = -1, -1, -1
	if m := separatorName.FindStringSubmatch(strings.TrimSpace(b.lines[0])); m != nil {
		b.file.names[strings.ToLower(m[1])] = true
	}
	for i := 1; i < len(b.lines); i++ {
		line := strings.TrimSpace(b.lines[i])
		if n := scriptLines(b.lines, i); n > 0 {
			i += n - 1
			continue
		}
		switch {
		case line == "":
		case strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//"):
			if m := markerLine.FindStringSubmatch(line); m != nil && b.marker < 0 {
				b.marker, b.key, b.id = i, strings.ToUpper(m[1])+" "+m[2], strings.Join(strings.Fields(m[3]), " ")
			} else if strings.HasPrefix(line, removedNote) && b.removed < 0 {
				b.removed = i
			}
			if m := nameDirective.FindStringSubmatch(line); m != nil {
				b.file.names[strings.ToLower(m[1])] = true
			}
		case line[0] == '@':
			if m := nameDirective.FindStringSubmatch(line); m != nil {
				b.file.names[strings.ToLower(m[1])] = true
			}
		case syncMethod.MatchString(line):
			b.request = i
			return
		}
	}
}

// scriptLines returns how many lines the "< { ... }" or "> { ... }" block
// starting at line i spans, or 0 when that line does not open one.
func scriptLines(lines []string, i int) int {
	first := strings.TrimSpace(lines[i])
	if first == "" || first[0] != '<' && first[0] != '>' {
		return 0
	}
	rest := strings.TrimSpace(first[1:])
	if rest == "" && (i+1 >= len(lines) || !strings.HasPrefix(strings.TrimSpace(lines[i+1]), "{")) {
		return 0
	}
	if rest != "" && rest[0] != '{' || strings.HasPrefix(rest, "{{") {
		return 0
	}
	text := strings.Join(lines[i:], "\n")
	return strings.Count(text[:sh.ScriptBlockLength(text)], "\n") + 1
}

// lineEnd is what follows the text of the block's lines: "\r" in a file with
// Windows line endings.
func (b *syncBlock) lineEnd() string {
	if b.file.eol == "\r\n" {
		return "\r"
	}
	return ""
}

func (b *syncBlock) setLine(i int, text string) {
	b.lines[i] = strings.TrimRight(text, "\r") + b.lineEnd()
}

func (b *syncBlock) insertLine(i int, text string) {
	end := b.lineEnd()
	if i >= len(b.lines) && b == b.file.blocks[len(b.file.blocks)-1] {
		// Past the last line of the file, which has no line break.
		b.lines[len(b.lines)-1] = strings.TrimRight(b.lines[len(b.lines)-1], "\r") + end
		end = ""
	}
	b.lines = append(b.lines[:i], append([]string{text + end}, b.lines[i:]...)...)
	b.shift(i, 1)
}

func (b *syncBlock) deleteLine(i int) {
	last := i == len(b.lines)-1 && b == b.file.blocks[len(b.file.blocks)-1]
	b.lines = append(b.lines[:i], b.lines[i+1:]...)
	if last { // the line above is now the file's last
		b.lines[i-1] = strings.TrimRight(b.lines[i-1], "\r")
	}
	if i == b.removed {
		b.removed = -1
	}
	b.shift(i+1, -1)
}

// shift moves the remembered line numbers at or after from.
func (b *syncBlock) shift(from, by int) {
	for _, index := range []*int{&b.marker, &b.request, &b.removed} {
		if *index >= from {
			*index += by
		}
	}
}

var variableLine = regexp.MustCompile(`^@([\w.-]+)\s*=\s*(.*)$`)

// variable returns the file's own value for a variable, and whether the file
// defines it at all, in an environment or otherwise.
func (f *syncFile) variable(name string) (value string, defined bool) {
	lines := append([]string{}, f.preamble...)
	for _, b := range f.blocks {
		lines = append(lines, b.lines...)
	}
	lines = append(lines, strings.Split(f.appendix.String(), "\n")...)
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if m := variableLine.FindStringSubmatch(line); m != nil && m[1] == name {
			return strings.TrimSpace(m[2]), true
		}
		if rest, ok := strings.CutPrefix(line, "@env."); ok {
			if _, key, found := strings.Cut(rest, "."); found && strings.HasPrefix(key, name) {
				if after := key[len(name):]; after == "" || strings.ContainsAny(after[:1], " \t=") {
					defined = true
				}
			}
		}
	}
	return "", defined
}

// addVariable puts a declaration below the file's other variables, or below
// the comments at the top when it has none.
func (f *syncFile) addVariable(line string) {
	end := ""
	if f.eol == "\r\n" {
		end = "\r"
	}
	at, plain := -1, false
	for i, existing := range f.preamble {
		t := strings.TrimSpace(existing)
		if !strings.HasPrefix(t, "@") {
			continue
		}
		if isPlain := !strings.HasPrefix(t, "@env."); isPlain || !plain {
			at, plain = i, isPlain
		}
	}
	insert := []string{line}
	if at >= 0 {
		at++
	} else {
		for at = 0; at < len(f.preamble); at++ {
			if t := strings.TrimSpace(f.preamble[at]); !strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "//") {
				break
			}
		}
		if at > 0 {
			insert = []string{"", line}
		}
		if at < len(f.preamble) && strings.TrimSpace(f.preamble[at]) != "" || at == len(f.preamble) && len(f.blocks) > 0 {
			insert = append(insert, "")
		}
	}
	// The last line of a file has no line break after it.
	atEnd := at >= len(f.preamble) && len(f.blocks) == 0
	for i := range insert {
		if !atEnd || i < len(insert)-1 {
			insert[i] += end
		}
	}
	if atEnd && at > 0 {
		f.preamble[at-1] = strings.TrimRight(f.preamble[at-1], "\r") + end
	}
	f.preamble = append(f.preamble[:at], append(insert, f.preamble[at:]...)...)
}

func (f *syncFile) content() string {
	lines := append([]string{}, f.preamble...)
	for _, b := range f.blocks {
		lines = append(lines, b.lines...)
	}
	content := strings.Join(lines, "\n")
	extra := f.appendix.String()
	if extra == "" {
		return content
	}
	if f.eol == "\r\n" {
		extra = strings.ReplaceAll(extra, "\n", "\r\n")
	}
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += f.eol
	}
	return content + extra
}
