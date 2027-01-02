package cli

import (
	"bytes"
	_ "embed"
	"encoding/xml"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func writeReport(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// forReport returns the redacted copy of a result.
func (r ResponseResult) forReport() ResponseResult {
	if r.report != nil {
		return *r.report
	}
	return r
}

type junitSuites struct {
	XMLName  xml.Name     `xml:"testsuites"`
	Name     string       `xml:"name,attr"`
	Tests    int          `xml:"tests,attr"`
	Failures int          `xml:"failures,attr"`
	Errors   int          `xml:"errors,attr"`
	Skipped  int          `xml:"skipped,attr"`
	Suites   []junitSuite `xml:"testsuite"`
}

type junitSuite struct {
	Name      string      `xml:"name,attr"`
	Tests     int         `xml:"tests,attr"`
	Failures  int         `xml:"failures,attr"`
	Errors    int         `xml:"errors,attr"`
	Skipped   int         `xml:"skipped,attr"`
	Time      string      `xml:"time,attr"`
	Timestamp string      `xml:"timestamp,attr"`
	Cases     []junitCase `xml:"testcase"`
}

type junitCase struct {
	Name    string       `xml:"name,attr"`
	Class   string       `xml:"classname,attr"`
	Time    string       `xml:"time,attr"`
	Failure *junitDetail `xml:"failure,omitempty"`
	Error   *junitDetail `xml:"error,omitempty"`
	Skipped *junitDetail `xml:"skipped,omitempty"`
}

type junitDetail struct {
	Message string `xml:"message,attr"`
	Text    string `xml:",chardata"`
}

// junitReport writes one suite per file. Each request is a test case, and so
// is each of its assertions.
func junitReport(runs []fileRun) ([]byte, error) {
	out := junitSuites{Name: "RawRequest"}
	for _, run := range runs {
		suite := junitSuite{Name: run.title(), Timestamp: run.Started.UTC().Format("2006-01-02T15:04:05")}
		add := func(c junitCase) {
			suite.Tests++
			switch {
			case c.Failure != nil:
				suite.Failures++
			case c.Error != nil:
				suite.Errors++
			case c.Skipped != nil:
				suite.Skipped++
			}
			suite.Cases = append(suite.Cases, c)
		}
		if run.Error != "" {
			add(junitCase{Name: "run", Class: run.title(), Time: "0", Error: &junitDetail{Message: xmlText(run.Error)}})
		}
		var total int64
		for _, original := range run.Results {
			r := original.forReport()
			total += r.ResponseTime
			c := junitCase{Name: xmlText(r.label()), Class: run.title(), Time: seconds(r.ResponseTime)}
			switch {
			case r.Skipped:
				c.Skipped = &junitDetail{Message: xmlText(r.Error)}
			case r.Error != "":
				c.Error = &junitDetail{Message: xmlText(r.Error), Text: r.Method + " " + xmlText(r.URL)}
			case r.Status >= 400 && !r.StatusExpected:
				c.Failure = &junitDetail{Message: "status " + strings.TrimSpace(r.StatusText), Text: r.Method + " " + xmlText(r.URL)}
			}
			add(c)
			for _, a := range r.Assertions {
				test := junitCase{Name: xmlText(r.label() + " > " + a.Message), Class: run.title(), Time: "0"}
				if !a.Passed {
					test.Failure = &junitDetail{Message: xmlText(a.Message)}
				}
				add(test)
			}
		}
		suite.Time = seconds(total)
		out.Tests += suite.Tests
		out.Failures += suite.Failures
		out.Errors += suite.Errors
		out.Skipped += suite.Skipped
		out.Suites = append(out.Suites, suite)
	}
	data, err := xml.MarshalIndent(out, "", "  ")
	return append([]byte(xml.Header), append(data, '\n')...), err
}

func seconds(ms int64) string { return fmt.Sprintf("%.3f", float64(ms)/1000) }

// xmlText drops characters that XML 1.0 does not allow.
func xmlText(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r == 0xFFFE || r == 0xFFFF {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
}

//go:embed report.html
var reportHTML string

var reportTemplate = template.Must(template.New("report").Funcs(template.FuncMap{
	"clip": func(s string) string {
		const limit = 20000
		if len(s) > limit {
			return strings.ToValidUTF8(s[:limit], "") + "\n… (shortened)"
		}
		return s
	},
}).Parse(reportHTML))

type reportRow struct {
	ResponseResult
	Label, State string
}

type reportSection struct {
	Title, Error string
	Rows         []reportRow
}

func htmlReport(runs []fileRun) ([]byte, error) {
	view := struct {
		Totals   totals
		Date     string
		Sections []reportSection
	}{Totals: count(runs), Date: time.Now().Format("2 January 2006, 15:04")}
	for _, run := range runs {
		section := reportSection{Title: run.title(), Error: run.Error}
		for _, original := range run.Results {
			r := original.forReport()
			state := "passed"
			if r.Skipped {
				state = "skipped"
			} else if r.Failed() {
				state = "failed"
			}
			section.Rows = append(section.Rows, reportRow{ResponseResult: r, Label: r.label(), State: state})
		}
		view.Sections = append(view.Sections, section)
	}
	var buf bytes.Buffer
	err := reportTemplate.Execute(&buf, view)
	return buf.Bytes(), err
}
