package cli

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// fileRun is one pass over one file, with one row of data.
type fileRun struct {
	File      string           `json:"file"`
	Iteration int              `json:"iteration,omitempty"` // 1-based; 0 when there is only one
	Results   []ResponseResult `json:"results"`
	Error     string           `json:"error,omitempty"`
	Started   time.Time        `json:"-"`
}

func (f fileRun) failed() bool {
	for _, r := range f.Results {
		if r.Failed() {
			return true
		}
	}
	return f.Error != ""
}

func runRequests(opts *Options, version string) int {
	fail := func(err error) int {
		fmt.Fprintf(os.Stderr, "Error: %s\n", err)
		return 1
	}
	paths := opts.Args
	if len(paths) == 0 {
		paths = []string{opts.File}
	}
	files, err := FindHttpFiles(paths)
	if err != nil {
		return fail(err)
	}
	rows, err := loadRows(opts.DataFile, opts.Iterations)
	if err != nil {
		return fail(err)
	}

	var runs []fileRun
	matched := false
	several := len(files) > 1 || len(rows) > 1
	started := time.Now()
	stop := false
	for i, row := range rows {
		for _, file := range files {
			run, found, err := runFile(opts, version, file, row, len(files) == 1)
			if err != nil {
				return fail(err)
			}
			matched = matched || found
			if !found {
				continue
			}
			if len(rows) > 1 {
				run.Iteration = i + 1
			}
			runs = append(runs, run)
			if several && opts.Output != OutputJSON {
				outputRun(run, opts.Output)
			}
			if stop = opts.Bail && run.failed(); stop {
				break
			}
		}
		if stop {
			break
		}
	}
	if !matched {
		if len(opts.RequestNames) > 0 {
			return fail(fmt.Errorf("no requests found matching: %s", strings.Join(opts.RequestNames, ", ")))
		}
		return fail(errors.New("no requests found"))
	}

	switch {
	case !several && runs[0].Error != "":
		return fail(errors.New(runs[0].Error))
	case !several:
		outputResults(runs[0].Results, opts.Output)
	case opts.Output == OutputJSON:
		data, _ := json.MarshalIndent(runs, "", "  ")
		fmt.Println(string(data))
	}
	if several && opts.Output == OutputFull {
		fmt.Println(summarize(runs, time.Since(started)))
	}

	for _, report := range []struct {
		path  string
		write func([]fileRun) ([]byte, error)
	}{{opts.ReportJUnit, junitReport}, {opts.ReportHTML, htmlReport}} {
		if report.path == "" {
			continue
		}
		data, err := report.write(runs)
		if err == nil {
			err = writeReport(report.path, data)
		}
		if err != nil {
			return fail(fmt.Errorf("cannot write report: %w", err))
		}
	}
	for _, run := range runs {
		if run.failed() {
			return 1
		}
	}
	return 0
}

func runFile(opts *Options, version, file string, row map[string]string, single bool) (run fileRun, found bool, err error) {
	run = fileRun{File: file, Started: time.Now()}
	content, err := os.ReadFile(file)
	if err != nil {
		return run, false, err
	}
	parsed := ParseHttpFile(string(content))
	var seeds []int
	for _, n := range opts.RequestIndexes {
		if n > len(parsed.Requests) {
			return run, false, fmt.Errorf("%s has %d request(s); there is no number %d", file, len(parsed.Requests), n)
		}
		seeds = append(seeds, n-1)
	}
	if len(opts.RequestNames) > 0 || len(seeds) == 0 {
		for _, i := range parsed.findIndexesByName(opts.RequestNames) {
			if !parsed.Requests[i].IsMock {
				seeds = append(seeds, i)
			}
		}
	}
	if len(seeds) == 0 {
		return run, false, nil
	}

	own := *opts
	own.File = file // anchors relative paths and file-scoped secrets
	own.Variables = map[string]string{}
	for k, v := range row {
		own.Variables[k] = v
	}
	for k, v := range opts.Variables {
		own.Variables[k] = v
	}
	runner := NewRunner(&own, version)
	if opts.SecretResolver != nil {
		runner.SetSecretResolver(opts.SecretResolver)
	}
	runner.SetLogCallback(func(level, source, message string) {
		fmt.Fprintf(os.Stderr, "[%s] [%s] %s\n", source, level, message)
	})
	runner.LoadFile(parsed)
	ws := runner.UseWorkspace(opts.Root, nil)
	for _, problem := range ws.Problem {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", problem)
	}
	_, shared := ws.Environments[opts.Environment]
	if _, ok := parsed.Environments[opts.Environment]; !ok && !shared && opts.Environment != "default" && single {
		fmt.Fprintf(os.Stderr, "Warning: %s defines no variables for environment '%s'\n", file, opts.Environment)
	}
	runner.StopOnFailure(opts.Bail)

	results, err := RunRequests(parsed.Requests, runner, seeds, nil)
	run.Results = results
	if err != nil {
		run.Error = err.Error()
	}
	run.redact(runner)
	return run, len(results) > 0 || run.Error != "", nil
}

// redact prepares the copy of each result that is printed and written to
// reports. Terminal output ends up in CI logs, so it is treated like a
// report. The raw results stay for chaining, @save and -o body.
func (f *fileRun) redact(runner *Runner) {
	f.Error = runner.Redact(f.Error)
	for i, result := range f.Results {
		body := result.Body
		result = runner.RedactResult(result)
		result.URL = runner.Redact(result.URL)
		result.Error = runner.Redact(result.Error)
		f.Results[i].report = &result
		f.Results[i].Body = body
	}
}

// ErrNoHttpFiles reports a folder without any request files.
var ErrNoHttpFiles = errors.New("no .http files")

// FindHttpFiles expands folders into the .http and .rest files below them.
func FindHttpFiles(paths []string) ([]string, error) {
	var files []string
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			files = append(files, path)
			continue
		}
		before := len(files)
		err = filepath.WalkDir(path, func(p string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := entry.Name()
			if entry.IsDir() {
				if p != path && (strings.HasPrefix(name, ".") || name == "node_modules" || strings.HasSuffix(name, ".responses")) {
					return filepath.SkipDir
				}
				return nil
			}
			if ext := strings.ToLower(filepath.Ext(name)); ext == ".http" || ext == ".rest" {
				files = append(files, p)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if len(files) == before {
			return nil, fmt.Errorf("%w in %s", ErrNoHttpFiles, path)
		}
	}
	return files, nil
}

// loadRows returns the variables for each iteration: one row per CSV line or
// JSON object, repeated for --iterations.
func loadRows(path string, iterations int) ([]map[string]string, error) {
	if iterations < 1 {
		iterations = 1
	}
	rows := []map[string]string{{}}
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if strings.EqualFold(filepath.Ext(path), ".json") {
			rows, err = jsonRows(data)
		} else {
			rows, err = csvRows(data)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if len(rows) == 0 {
			return nil, fmt.Errorf("%s has no rows", path)
		}
	}
	var out []map[string]string
	for i := 0; i < iterations; i++ {
		out = append(out, rows...)
	}
	return out, nil
}

func csvRows(data []byte) ([]map[string]string, error) {
	reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(data), "\ufeff")))
	reader.TrimLeadingSpace = true
	records, err := reader.ReadAll()
	if err != nil || len(records) == 0 {
		return nil, err
	}
	var rows []map[string]string
	for _, record := range records[1:] {
		row := map[string]string{}
		for i, name := range records[0] {
			row[strings.TrimSpace(name)] = record[i]
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func jsonRows(data []byte) ([]map[string]string, error) {
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(data, &items); err != nil {
		return nil, fmt.Errorf("expected a list of objects: %w", err)
	}
	rows := make([]map[string]string, len(items))
	for i, item := range items {
		rows[i] = map[string]string{}
		for name, raw := range item {
			var s string
			if json.Unmarshal(raw, &s) != nil {
				s = string(raw) // numbers and objects stay as written
			}
			rows[i][name] = s
		}
	}
	return rows, nil
}

func (f fileRun) title() string {
	if f.Iteration > 0 {
		return fmt.Sprintf("%s (iteration %d)", f.File, f.Iteration)
	}
	return f.File
}

func outputRun(run fileRun, format OutputFormat) {
	if format != OutputFull {
		outputResults(run.Results, format)
		return
	}
	fmt.Printf("%s\n", run.title())
	if run.Error != "" {
		fmt.Printf("  FAIL %s\n", run.Error)
	}
	for _, r := range run.Results {
		r = r.forReport()
		mark := "PASS"
		if r.Skipped {
			mark = "SKIP"
		} else if r.Failed() {
			mark = "FAIL"
		}
		detail := fmt.Sprintf("%s, %dms", strings.TrimSpace(r.StatusText), r.ResponseTime)
		if r.Error != "" {
			detail = r.Error
		}
		fmt.Printf("  %s %s (%s)\n", mark, r.label(), detail)
		for _, a := range r.Assertions {
			if !a.Passed {
				fmt.Printf("       failed: %s\n", a.Message)
			}
		}
	}
	fmt.Println()
}

func (r ResponseResult) label() string {
	if r.RequestName != "" {
		return r.RequestName
	}
	return r.Method + " " + r.URL
}

// totals counts requests and assertions. Errors counts files whose run could
// not start or finish, which are not requests.
type totals struct{ Requests, Passed, Failed, Skipped, Assertions, FailedAssertions, Errors int }

func count(runs []fileRun) totals {
	var t totals
	for _, run := range runs {
		if run.Error != "" {
			t.Errors++
		}
		for _, r := range run.Results {
			t.Requests++
			switch {
			case r.Skipped:
				t.Skipped++
			case r.Failed():
				t.Failed++
			default:
				t.Passed++
			}
			t.Assertions += len(r.Assertions)
			t.FailedAssertions += r.FailedAssertions()
		}
	}
	return t
}

func summarize(runs []fileRun, took time.Duration) string {
	t := count(runs)
	problems := ""
	if t.Errors > 0 {
		problems = fmt.Sprintf(" File errors: %d.", t.Errors)
	}
	return fmt.Sprintf("%d requests: %d passed, %d failed, %d skipped.%s Assertions: %d passed, %d failed. Took %s.",
		t.Requests, t.Passed, t.Failed, t.Skipped, problems, t.Assertions-t.FailedAssertions, t.FailedAssertions, took.Round(time.Millisecond))
}
