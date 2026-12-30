package importers

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// brunoFile is a request, folder or collection file in either of Bruno's
// formats, before inheritance is applied.
type brunoFile struct {
	request
	Kind        string // meta type: http, graphql, folder, ...
	Seq         float64
	InheritAuth bool
	Vars        []pair // pre-request variables
}

// ImportBrunoCollection converts a Bruno collection folder. Both .bru files
// and the newer OpenCollection YAML are understood, also side by side.
func ImportBrunoCollection(dir string) (*ImportResult, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("cannot access directory: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dir)
	}
	doc := &document{Source: "Bruno", Title: filepath.Base(dir)}
	files := map[string][]brunoFile{} // by folder
	scopes := map[string]brunoFile{}

	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		if entry.IsDir() {
			if rel != "." && (rel == "environments" || entry.Name() == "node_modules" || strings.HasPrefix(entry.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".bru" && ext != ".yml" && ext != ".yaml" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		file, err := doc.readBrunoFile(data, ext)
		if err != nil {
			doc.warn("%s was skipped: %v", filepath.ToSlash(rel), err)
			return nil
		}
		folder := filepath.ToSlash(filepath.Dir(rel))
		base := strings.TrimSuffix(entry.Name(), filepath.Ext(path))
		if base == "folder" || rel == entry.Name() && (base == "collection" || base == "opencollection") {
			if base == "opencollection" && file.Name != "" {
				doc.Title = file.Name
			}
			if existing, ok := scopes[folder]; !ok || len(existing.Headers)+len(existing.Auth) == 0 {
				scopes[folder] = file
			}
			return nil
		}
		if file.Name == "" {
			file.Name = base
		}
		files[folder] = append(files[folder], file)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, errors.New("no Bruno requests found in " + dir)
	}
	if err := doc.readBrunoEnvironments(filepath.Join(dir, "environments")); err != nil {
		return nil, err
	}

	for _, folder := range sortedKeys(files) {
		requests := files[folder]
		sort.SliceStable(requests, func(i, j int) bool { return requests[i].Seq < requests[j].Seq })
		for _, file := range requests {
			doc.addBrunoRequest(file, folder, scopes)
		}
	}
	return doc.result(), nil
}

// addBrunoRequest applies what the collection and folders pass down.
func (d *document) addBrunoRequest(file brunoFile, folder string, scopes map[string]brunoFile) {
	r := file.request
	chain := []brunoFile{scopes["."]}
	if folder != "." {
		r.Group = folder
		path := ""
		for _, part := range strings.Split(folder, "/") {
			path = strings.TrimPrefix(path+"/"+part, "/")
			chain = append(chain, scopes[path])
		}
	}
	vars := []pair{}
	var pre, post []string
	for i, scope := range chain {
		if i == 0 {
			d.addVars(scope.Vars)
		} else {
			vars = append(vars, scope.Vars...)
		}
		pre = append(pre, scope.Pre...)
		post = append(post, scope.Post...)
	}
	for i := len(chain) - 1; i >= 0; i-- {
		for _, h := range chain[i].Headers {
			r.defaultHeader(h.Key, h.Value)
		}
		if file.InheritAuth && len(r.Auth) == 0 {
			r.Auth = chain[i].Auth
		}
	}
	vars = append(vars, file.Vars...)
	var assign strings.Builder
	for _, v := range vars {
		value := quoteJS(v.Value)
		if strings.Contains(v.Value, "{{") {
			value = "bru.interpolate(" + value + ")"
		}
		fmt.Fprintf(&assign, "setVar(%s, %s);\n", quoteJS(v.Key), value)
	}
	r.Pre = append(append([]string{assign.String()}, pre...), r.Pre...)
	r.Post = append(post, r.Post...)
	d.Requests = append(d.Requests, r)
}

func (d *document) addVars(vars []pair) {
	for _, v := range vars {
		known := false
		for _, existing := range d.Vars {
			known = known || existing.Key == v.Key
		}
		if !known {
			d.Vars = append(d.Vars, v)
		}
	}
}

func (d *document) readBrunoFile(data []byte, ext string) (brunoFile, error) {
	if ext == ".bru" {
		return d.parseBru(string(data))
	}
	return d.parseBrunoYAML(data)
}

func (d *document) readBrunoEnvironments(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		ext := filepath.Ext(entry.Name())
		if entry.IsDir() || ext != ".bru" && ext != ".yml" && ext != ".yaml" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return err
		}
		env := environment{Name: strings.TrimSuffix(entry.Name(), ext)}
		if ext == ".bru" {
			d.bruEnvironment(&env, string(data))
		} else if err := d.yamlEnvironment(&env, data); err != nil {
			d.warn("Environment %q was skipped: %v", env.Name, err)
			continue
		}
		d.Envs = append(d.Envs, env)
	}
	return nil
}

// assertionScript turns "res.body.id: eq 1" into a test.
func (d *document) assertionScript(expression, operator, value string) string {
	arg := assertionValue(value)
	matchers := map[string]string{
		"eq": "to.equal(%s)", "neq": "to.not.equal(%s)", "gt": "to.be.above(%s)", "gte": "to.be.least(%s)",
		"lt": "to.be.below(%s)", "lte": "to.be.most(%s)", "contains": "to.include(%s)", "notContains": "to.not.include(%s)",
		"length": "to.have.lengthOf(%s)", "matches": "to.match(%s)", "notMatches": "to.not.match(%s)",
		"isEmpty": "to.be.empty", "isNotEmpty": "to.not.be.empty", "isNull": "to.be.null", "isUndefined": "to.be.undefined",
		"isDefined": "to.not.be.undefined", "isTruthy": "to.be.ok", "isFalsy": "to.not.be.ok",
		"isNumber": "to.be.a('number')", "isString": "to.be.a('string')", "isBoolean": "to.be.a('boolean')",
		"isArray": "to.be.an('array')", "isJson": "to.be.an('object')",
	}
	format, ok := matchers[operator]
	if operator == "in" || operator == "notIn" {
		var items []string
		for _, item := range strings.Split(strings.Trim(value, "[]"), ",") {
			items = append(items, assertionValue(strings.TrimSpace(item)))
		}
		arg, format, ok = "["+strings.Join(items, ", ")+"]", "to.be.oneOf(%s)", true
		if operator == "notIn" {
			format = "to.not.be.oneOf(%s)"
		}
	}
	if !ok {
		d.warn("The assertion %q uses %q, which could not be converted.", expression, operator)
		return ""
	}
	if operator == "matches" || operator == "notMatches" {
		arg = quoteJS(strings.Trim(value, "/"))
	}
	if strings.Contains(format, "%s") {
		format = fmt.Sprintf(format, arg)
	}
	title := strings.TrimSpace(expression + " " + operator + " " + value)
	return fmt.Sprintf("test(%s, () => { expect(%s).%s; });", quoteJS(title), bodyExpression(expression), format)
}
