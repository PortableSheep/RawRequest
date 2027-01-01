package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"rawrequest/internal/schemacheck"
	sr "rawrequest/internal/scriptruntime"
	tpl "rawrequest/internal/templating"
)

// Directives that decide whether, when and how often a request is sent, and
// check its response without a script:
//
//	@if {{env}} != prod            skip unless this holds
//	@skip                          never run (while working on something else)
//	@delay 500ms                   wait before sending
//	@retry 5 2s                    up to 5 more attempts, 2s apart, while it fails
//	@expect status == 200          one check per line; see evalCondition
//	@expect body.items[0].id exists
//	@save ./out/report.pdf         write the response body to a file
//
// Together @retry and @expect poll: the request repeats until the checks pass.

const maxRetries = 100

// runFlow wraps send with the request's @if, @skip, @delay and @retry.
func (r *Runner) runFlow(req Request, responses map[string]map[string]interface{}, send func() ResponseResult) ResponseResult {
	skipped := func(why string) ResponseResult {
		return ResponseResult{RequestName: req.Name, Method: req.Method, URL: r.Redact(req.URL), Headers: map[string]string{},
			Skipped: true, Warnings: []string{"Skipped: " + why}}
	}
	if req.Skip {
		return skipped("@skip")
	}
	if cond := strings.TrimSpace(req.If); cond != "" {
		ok, err := evalCondition(r.resolve(cond, responses), nil)
		if err != nil {
			res := skipped("")
			res.Skipped, res.Warnings, res.Error = false, nil, "@if "+cond+": "+err.Error()
			return res
		}
		if !ok {
			return skipped("@if " + cond + " does not hold")
		}
	}
	if d, ok := parseWait(r.resolveVariables(req.Delay)); ok && !sleepCtx(r.ctx, d) {
		res := skipped("")
		res.Skipped, res.Warnings, res.Error, res.Cancelled = false, nil, "Cancelled", true
		return res
	}

	retries, pause := parseRetry(r.resolveVariables(req.Retry))
	result := send()
	attempt := 1
	for ; attempt <= retries && result.Failed() && !result.Cancelled; attempt++ {
		if !sleepCtx(r.ctx, pause) {
			break
		}
		result = send()
	}
	if attempt > 1 {
		outcome := "succeeded"
		if result.Failed() {
			outcome = "still failing"
		}
		result.Warnings = append(result.Warnings, fmt.Sprintf("Sent %d times (@retry): %s", attempt, outcome))
	}
	return result
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	select {
	case <-time.After(d):
		return true
	case <-ctx.Done():
		return false
	}
}

// parseWait reads "500ms", "2s" or a bare number of milliseconds.
func parseWait(s string) (time.Duration, bool) {
	ms, err := parseTimeout(s)
	if err != nil || ms < 0 {
		return 0, false
	}
	return time.Duration(ms) * time.Millisecond, true
}

// parseRetry reads "@retry <count> [<pause>]". The pause defaults to 1s.
func parseRetry(s string) (count int, pause time.Duration) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return 0, 0
	}
	count, err := strconv.Atoi(fields[0])
	if err != nil || count < 0 {
		return 0, 0
	}
	pause = time.Second
	if len(fields) > 1 {
		if d, ok := parseWait(fields[1]); ok {
			pause = d
		}
	}
	return min(count, maxRetries), pause
}

func flowProblem(name, value string) string {
	if strings.Contains(value, "{{") && name != "expect" && name != "if" {
		return ""
	}
	// A directive's value runs to the end of the line, so "@if a == b # why"
	// would compare against "b # why". Say so instead of misbehaving.
	if i := strings.Index(value, " # "); i >= 0 || strings.HasSuffix(value, " #") {
		return "@" + name + " cannot end with a comment; put the # comment on its own line"
	}
	switch name {
	case "delay":
		if _, ok := parseWait(value); !ok {
			return "@delay needs a time such as 500ms or 2s"
		}
	case "retry":
		fields := strings.Fields(value)
		n, err := strconv.Atoi(firstOr(fields, ""))
		if err != nil || n < 1 || n > maxRetries {
			return fmt.Sprintf("@retry needs how many more times to try (1-%d), then optionally how long to wait, as in @retry 5 2s", maxRetries)
		}
		if len(fields) > 1 {
			if _, ok := parseWait(fields[1]); !ok {
				return "The wait after @retry's count must be a time such as 500ms or 2s"
			}
		}
		if len(fields) > 2 {
			return "@retry takes a count and a wait, as in @retry 5 2s; nothing may follow them"
		}
	case "if", "expect":
		if _, _, _, err := splitCondition(value); err != nil {
			return "@" + name + ": " + err.Error()
		}
	case "save", "openapi":
		if value == "" {
			return "@" + name + " needs a file path"
		}
	}
	return ""
}

func firstOr(list []string, fallback string) string {
	if len(list) > 0 {
		return list[0]
	}
	return fallback
}

// A condition is "<subject> <operator> [<value>]".
//
// In @expect the subject names part of the response: status, time (ms), size
// (bytes), header <Name>, body (the text), or a path into a JSON body such
// as body.items[0].id or $.items[0].id. In @if there is no response, so the
// subject is plain text, usually a {{variable}}.
//
// Operators: == != < <= > >= contains matches (a regular expression) exists,
// each of which "not" may precede. Numbers compare as numbers, everything
// else as text; quotes around a value are optional.
var conditionOps = []string{"==", "!=", "<=", ">=", "<", ">", "contains", "matches", "exists"}

var conditionSplit = regexp.MustCompile(`^(.*?)\s+(not\s+)?(==|!=|<=|>=|<|>|contains|matches|exists)(?:\s+(.*))?$`)

func splitCondition(text string) (subject, op, value string, err error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", "", "", fmt.Errorf("nothing to check; write for example status == 200")
	}
	// "x exists" has no value, and "not exists" may end the line.
	m := conditionSplit.FindStringSubmatch(text)
	if m == nil {
		return "", "", "", fmt.Errorf("no comparison found; use one of %s", strings.Join(conditionOps, " "))
	}
	subject, op, value = strings.TrimSpace(m[1]), m[3], strings.TrimSpace(m[4])
	if m[2] != "" {
		op = "not " + op
	}
	if strings.HasSuffix(op, "exists") {
		if value != "" {
			return "", "", "", fmt.Errorf("exists takes no value")
		}
	} else if value == "" {
		return "", "", "", fmt.Errorf("%s needs a value to compare with", op)
	}
	if strings.HasSuffix(op, "matches") {
		if _, err := regexp.Compile(unquoteValue(value)); err != nil {
			return "", "", "", fmt.Errorf("the pattern after matches is not a valid regular expression")
		}
	}
	return subject, op, value, nil
}

// responseFacts is what @expect can look at.
type responseFacts struct {
	status  int
	timeMs  int64
	size    int64
	headers map[string]string
	body    string
}

// evalCondition evaluates text. With no response, the subject is literal.
func evalCondition(text string, resp *responseFacts) (bool, error) {
	ok, _, err := evalConditionDetail(text, resp)
	return ok, err
}

func evalConditionDetail(text string, resp *responseFacts) (ok bool, actual string, err error) {
	subject, op, value, err := splitCondition(text)
	if err != nil {
		return false, "", err
	}
	actual, found := unquoteValue(subject), true
	if resp != nil {
		actual, found = resp.lookup(subject)
	} else if len(tpl.Unresolved(subject)) > 0 {
		actual, found = "", false // a variable nothing has set
	}
	negate := strings.HasPrefix(op, "not ")
	op = strings.TrimPrefix(op, "not ")
	want := unquoteValue(value)

	switch op {
	case "exists":
		ok = found
	case "contains":
		ok = found && strings.Contains(actual, want)
	case "matches":
		ok = found && regexp.MustCompile(want).MatchString(actual)
	default:
		ok = found && compare(actual, want, op)
	}
	if !found {
		actual = "(nothing)"
	}
	return ok != negate, actual, nil
}

func compare(actual, want, op string) bool {
	a, errA := strconv.ParseFloat(actual, 64)
	w, errW := strconv.ParseFloat(want, 64)
	cmp := strings.Compare(actual, want)
	if errA == nil && errW == nil {
		switch {
		case a < w:
			cmp = -1
		case a > w:
			cmp = 1
		default:
			cmp = 0
		}
	}
	switch op {
	case "==":
		return cmp == 0
	case "!=":
		return cmp != 0
	case "<":
		return cmp < 0
	case "<=":
		return cmp <= 0
	case ">":
		return cmp > 0
	default:
		return cmp >= 0
	}
}

func unquoteValue(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	return v
}

func (f *responseFacts) lookup(subject string) (string, bool) {
	lower := strings.ToLower(subject)
	switch lower {
	case "status":
		return strconv.Itoa(f.status), true
	case "time", "duration", "responsetime":
		return strconv.FormatInt(f.timeMs, 10), true
	case "size":
		return strconv.FormatInt(f.size, 10), true
	case "body":
		return f.body, true
	}
	for _, prefix := range []string{"header ", "headers.", "header."} {
		if strings.HasPrefix(lower, prefix) {
			name := strings.TrimSpace(subject[len(prefix):])
			for k, v := range f.headers {
				if strings.EqualFold(k, name) {
					return v, true
				}
			}
			return "", false
		}
	}
	for _, prefix := range []string{"body.", "body[", "json.", "json[", "$.", "$["} {
		if strings.HasPrefix(lower, prefix) {
			path := subject[len(prefix)-1:]
			return tpl.JSONPath(f.body, strings.TrimPrefix(path, "."))
		}
	}
	return "", false
}

// checkExpectations runs the request's @expect lines against its response.
func (r *Runner) checkExpectations(req Request, result *ResponseResult, responses map[string]map[string]interface{}) []sr.AssertionResult {
	if len(req.Expect) == 0 {
		return nil
	}
	facts := &responseFacts{status: result.Status, timeMs: result.ResponseTime, size: result.Size, headers: result.Headers, body: string(result.rawBody)}
	out := make([]sr.AssertionResult, 0, len(req.Expect))
	for _, line := range req.Expect {
		line = strings.TrimSpace(line)
		ok, actual, err := evalConditionDetail(r.resolve(line, responses), facts)
		message := line
		switch {
		case err != nil:
			ok, message = false, line+": "+err.Error()
		case !ok:
			if len(actual) > 120 {
				actual = actual[:117] + "..."
			}
			message = fmt.Sprintf("%s (was %s)", line, r.Redact(actual))
		}
		if subject, _, _, splitErr := splitCondition(line); ok && splitErr == nil && strings.EqualFold(subject, "status") {
			result.StatusExpected = true
		}
		out = append(out, sr.AssertionResult{Passed: ok, Message: message, Stage: "expect"})
	}
	return out
}

// checkOpenAPI implements @openapi: the response must be one the document
// describes. Each mismatch is a failed check.
func (r *Runner) checkOpenAPI(req Request, sentURL string, result *ResponseResult) []sr.AssertionResult {
	path := strings.TrimSpace(r.resolveVariables(unquote(req.OpenAPI)))
	if path == "" {
		return nil
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(r.baseDir, path)
	}
	fail := func(message string) []sr.AssertionResult {
		return []sr.AssertionResult{{Passed: false, Message: "@openapi: " + message, Stage: "openapi"}}
	}
	spec := r.specs[path]
	if spec == nil {
		loaded, err := schemacheck.Load(path, r.transport.Options.ReadFile)
		if err != nil {
			return fail(err.Error())
		}
		if r.specs == nil {
			r.specs = map[string]*schemacheck.Spec{}
		}
		spec, r.specs[path] = loaded, loaded
	}
	problems := spec.Validate(result.Method, sentURL, result.Status, result.ContentType, result.rawBody)
	if len(problems) == 0 {
		return []sr.AssertionResult{{Passed: true, Message: "Response matches " + filepath.Base(path), Stage: "openapi"}}
	}
	out := make([]sr.AssertionResult, 0, len(problems))
	for _, p := range problems {
		out = append(out, sr.AssertionResult{Passed: false, Message: r.Redact(p.String()), Stage: "openapi"})
	}
	return out
}

// saveTarget turns an @save path into the file to write. The path may contain
// values from a response, and request files are shared between people, so a
// file may only be written below the workspace (or, without one, below the
// request file's folder). Links are followed before the check.
func (r *Runner) saveTarget(target string) (string, error) {
	outside := errors.New("the file must be inside the folder of the request file or its workspace")
	base := absClean(r.baseDir)
	if filepath.IsAbs(target) {
		return "", outside
	}
	target = filepath.Join(base, target)
	top := base
	if r.wsRoot != "" {
		if root := absClean(r.wsRoot); isBelow(root, base) {
			top = root
		}
	}
	if real, err := filepath.EvalSymlinks(top); err == nil {
		top = real
	}
	// Resolve the part of the path that already exists; the rest is created.
	existing, rest := target, ""
	for {
		if real, err := filepath.EvalSymlinks(existing); err == nil {
			existing = real
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return "", outside
		}
		rest = filepath.Join(filepath.Base(existing), rest)
		existing = parent
	}
	final := filepath.Join(existing, rest)
	if final == top || !isBelow(top, final) {
		return "", outside
	}
	if info, err := os.Lstat(final); err == nil && !info.Mode().IsRegular() {
		return "", errors.New(filepath.Base(final) + " exists and is not an ordinary file")
	}
	return final, nil
}

// isBelow reports whether path is dir or inside it.
func isBelow(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

// saveBody implements @save. It returns a warning when it could not.
func (r *Runner) saveBody(req Request, result *ResponseResult, responses map[string]map[string]interface{}) string {
	target := strings.TrimSpace(tpl.ResolveDynamic(r.resolve(unquote(req.Save), responses)))
	if target == "" {
		return ""
	}
	if r.transport.Options.ReadFile != nil {
		return "@save is not available here: this host limits which files requests may touch"
	}
	if len(tpl.Unresolved(target)) > 0 {
		return "@save: no value for a placeholder in " + target
	}
	target, err := r.saveTarget(target)
	if err != nil {
		return "@save: " + err.Error()
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "@save: " + err.Error()
	}
	if err := os.WriteFile(target, result.rawBody, 0o644); err != nil {
		return "@save: " + err.Error()
	}
	return ""
}
