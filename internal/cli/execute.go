package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"rawrequest/internal/engine"
	hcl "rawrequest/internal/httpclientlogic"
	se "rawrequest/internal/scriptexec"
	sh "rawrequest/internal/scripthelpers"
	sr "rawrequest/internal/scriptruntime"
	tpl "rawrequest/internal/templating"
	vj "rawrequest/internal/varsjson"
)

// SentRequest is the request as it went out, with credentials masked.
type SentRequest struct {
	Name    string            `json:"name,omitempty"`
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body,omitempty"`
}

// ExecuteRequest performs a single request with no earlier responses to
// refer to.
func (r *Runner) ExecuteRequest(req Request) ResponseResult {
	return r.ExecuteRequestWithResponses(req, nil)
}

// ExecuteRequestWithResponses is ExecuteRequest for one step of a chain:
// {{login.response...}} and {{requestN.response...}} resolve against
// responses.
func (r *Runner) ExecuteRequestWithResponses(req Request, responses map[string]map[string]interface{}) ResponseResult {
	return r.runFlow(req, responses, func() ResponseResult { return r.executeRequest(req, responses) })
}

func (r *Runner) executeRequest(req Request, responses map[string]map[string]interface{}) (result ResponseResult) {
	result = ResponseResult{RequestName: req.Name, Line: req.Line, Method: req.Method, URL: req.URL, Headers: map[string]string{}}

	headers := make(map[string]string, len(req.Headers))
	for k, v := range req.Headers {
		headers[k] = v
	}
	scriptCtx := &sr.ExecutionContext{
		Request: map[string]interface{}{
			"method": req.Method, "url": req.URL, "headers": headers, "body": req.Body, "name": req.Name,
		},
		ResponseStore: responses,
	}
	log := func(level, source, message string) {
		if message = strings.TrimSpace(r.Redact(message)); message == "" {
			return
		}
		result.ScriptLogs = append(result.ScriptLogs, ScriptLogEntry{
			Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
			Level:     strings.ToLower(level), Source: source, Message: message,
		})
		if r.logCallback != nil {
			r.logCallback(level, source, message)
		}
	}
	var checks []sr.AssertionResult
	defer func() { result.Assertions = append(scriptCtx.Assertions, checks...) }()

	// Scripts run before placeholders are resolved, so setVar in a pre-script
	// affects the request it belongs to.
	r.runScript(req.PreScript, scriptCtx, "pre", log)
	if err := r.ctx.Err(); err != nil {
		result.Error, result.Cancelled = "Cancelled", true
		return result
	}
	if v, ok := scriptCtx.Request["method"].(string); ok {
		req.Method = strings.ToUpper(v)
	}
	if v, ok := scriptCtx.Request["url"].(string); ok {
		req.URL = v
	}
	switch v := scriptCtx.Request["body"].(type) {
	case string:
		req.Body = v
	case map[string]interface{}, []interface{}:
		if data, err := json.Marshal(v); err == nil {
			req.Body = string(data)
		}
	}
	headers = sh.ToStringMap(scriptCtx.Request["headers"])

	req.Headers = headers
	in := r.resolveRequest(req, func(s string) string { return tpl.ResolveDynamic(r.resolve(s, responses)) })
	url, body, opts := in.URL, in.Body, in.Options
	headers = in.Headers

	r.rememberCredentials(opts.Auth)
	result.Method, result.URL = req.Method, r.Redact(url)
	result.Request = r.sentRequest(req.Name, req.Method, url, headers, body, nil)

	// A URL, header or credential with a literal {{placeholder}} is never
	// what was meant. A body may legitimately contain template text.
	if err := checkResolved(in); err != nil {
		result.Error = err.Error()
		if r.secretProblem != "" {
			result.Error += ". " + r.secretProblem
		}
		return result
	}
	if missing := tpl.Unresolved(body); len(missing) > 0 {
		result.Warnings = append(result.Warnings, "Body sent with unresolved {{"+strings.Join(missing, "}}, {{")+"}}")
	}

	if r.verbose {
		fmt.Fprintf(os.Stderr, "==> %s %s\n", req.Method, result.URL)
		for k, v := range result.Request.Headers {
			fmt.Fprintf(os.Stderr, "    %s: %s\n", k, v)
		}
		if body != "" {
			fmt.Fprintf(os.Stderr, "    Body: %s\n", truncate(result.Request.Body, 100))
		}
	}

	out, err := engine.Do(r.ctx, in)
	result.Method, result.URL = out.Method, r.Redact(out.URL)
	sent := out.RequestHeaders
	if sent == nil {
		sent = headers
	}
	result.Request = r.sentRequest(req.Name, out.Method, out.URL, sent, out.Body, out.Sensitive)
	if err != nil {
		result.Error, result.Cancelled = r.describeError(err, opts.Timeout)
		return result
	}

	result.Status, result.StatusText = out.StatusCode, out.StatusText
	result.ResponseTime = out.Timing.Total
	result.Timing = TimingInfo(out.Timing)
	result.Size = out.Size
	result.Headers = out.ResponseHeaders
	for _, hop := range out.Redirects {
		hop.URL = r.Redact(hop.URL)
		result.Redirects = append(result.Redirects, hop)
	}
	result.rawBody = out.ExecuteOutput.Body
	result.ContentType = out.ResponseHeaders["content-type"]
	result.IsBinary = hcl.IsBinaryContentType(result.ContentType) || hcl.IsBinaryBody(result.rawBody)
	if result.IsBinary {
		if result.ContentType == "" {
			result.ContentType = hcl.SniffContentType(result.rawBody)
		}
		result.Body = fmt.Sprintf("[Binary response: %s, %d bytes]", result.ContentType, result.Size)
	} else {
		result.Body = string(result.rawBody)
		vj.ApplyFromJSON(r.responseVars, result.Body)
	}

	if strings.TrimSpace(req.PostScript) != "" {
		scriptCtx.Response = map[string]interface{}{
			"status": out.StatusCode, "statusText": out.StatusText, "headers": out.ResponseHeaders,
			"body": string(result.rawBody), "text": string(result.rawBody),
			"responseTime": out.Timing.Total, "size": out.Size,
		}
		var jsonData interface{}
		if json.Unmarshal(result.rawBody, &jsonData) == nil {
			scriptCtx.Response["json"] = jsonData
		}
		scriptCtx.Variables = nil
		r.runScript(req.PostScript, scriptCtx, "post", log)
	}
	checks = append(r.checkExpectations(req, &result, responses), r.checkOpenAPI(req, out.URL, &result)...)
	if req.Save != "" {
		if warning := r.saveBody(req, &result, responses); warning != "" {
			result.Warnings = append(result.Warnings, warning)
		}
	}
	return result
}

// resolveRequest fills in a request's placeholders, ready for engine.Do.
func (r *Runner) resolveRequest(req Request, resolve func(string) string) engine.Input {
	in := r.transport
	in.Method, in.URL, in.Body = req.Method, resolve(req.URL), resolve(req.Body)
	in.Headers = make(map[string]string, len(req.Headers))
	for k, v := range req.Headers {
		in.Headers[k] = resolve(v)
	}
	in.Options = req.Options.MapStrings(resolve)
	in.Options.BaseDir, in.Options.ReadFile = r.baseDir, r.transport.Options.ReadFile
	if req.Timeout > 0 {
		in.Options.Timeout = req.Timeout
	}
	if in.Options.Timeout <= 0 {
		in.Options.Timeout = int(r.timeout / time.Millisecond)
	}
	in.UserAgent = fmt.Sprintf("RawRequest/%s", r.version)
	in.Jar = r.jar
	return in
}

// checkResolved refuses a URL, header or directive with a placeholder that
// has no value.
func checkResolved(in engine.Input) error {
	o := in.Options
	required := append([]string{in.URL, o.Proxy, o.CA, o.Cert, o.Key, o.Proto}, o.Auth...)
	for _, v := range in.Headers {
		required = append(required, v)
	}
	if missing := tpl.Unresolved(required...); len(missing) > 0 {
		sort.Strings(missing)
		return errors.New("Not sent: no value for {{" + strings.Join(missing, "}}, {{") + "}}")
	}
	return nil
}

// PrepareLoad resolves a request once for repeated sending. {{$uuid}} and
// other generated values are left for engine.Do, which renews them each time.
func (r *Runner) PrepareLoad(req Request) (engine.Input, error) {
	in := r.resolveRequest(req, r.resolveVariables)
	probe := in
	probe.URL = tpl.ResolveDynamic(in.URL)
	probe.Headers = make(map[string]string, len(in.Headers))
	for k, v := range in.Headers {
		probe.Headers[k] = tpl.ResolveDynamic(v)
	}
	in.Jar = nil // virtual users are independent
	return in, checkResolved(probe)
}

func (r *Runner) runScript(raw string, ctx *sr.ExecutionContext, stage string, log func(level, source, message string)) {
	script := sh.CleanScript(raw)
	if r.noScripts || script == "" {
		return
	}
	se.Execute(script, ctx, stage, se.Dependencies{
		Context:           r.ctx,
		Timeout:           r.scriptTimeout,
		VariablesSnapshot: r.variablesSnapshot,
		GetVar:            r.getVariable,
		SetVar:            r.setFromScript,
		AppendLog:         log,
		ReadModule:        r.readModule,
		Send: func(request map[string]interface{}) (map[string]interface{}, error) {
			return r.sendFromScript(request, ctx.ResponseStore)
		},
	})
}

func (r *Runner) describeError(err error, timeoutMs int) (message string, cancelled bool) {
	if errors.Is(r.ctx.Err(), context.Canceled) {
		return "Cancelled", true
	}
	prefix := "Request failed: "
	var execErr *hcl.ExecuteError
	if errors.As(err, &execErr) {
		switch execErr.Stage {
		case hcl.StageCreateRequest:
			prefix = "Request not sent: "
		case hcl.StageReadBody:
			prefix = "Error reading response: "
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Sprintf("%stimeout after %dms", prefix, timeoutMs), false
	}
	return prefix + r.Redact(err.Error()), false
}

// rememberCredentials makes Redact cover secrets written directly in @auth,
// which could otherwise surface in a URL or an error message.
func (r *Runner) rememberCredentials(auth []string) {
	if len(auth) < 2 {
		return
	}
	switch strings.ToLower(auth[0]) {
	case "bearer":
		r.usedSecrets[auth[1]] = true
	case "basic", "digest", "ntlm", "apikey":
		if len(auth) > 2 {
			r.usedSecrets[auth[2]] = true
		}
	}
	for _, token := range auth[1:] {
		for _, key := range []string{"client_secret=", "password=", "secret_key=", "session_token="} {
			if v, ok := strings.CutPrefix(token, key); ok {
				r.usedSecrets[v] = true
			}
		}
	}
}

// RedactResult hides resolved secrets a server echoed back.
func (r *Runner) RedactResult(result ResponseResult) ResponseResult {
	result.Body = r.Redact(result.Body)
	headers := make(map[string]string, len(result.Headers))
	for k, v := range result.Headers {
		headers[k] = r.Redact(v)
	}
	result.Headers = headers
	// A new slice, because the caller may still show the original.
	assertions := append([]sr.AssertionResult(nil), result.Assertions...)
	for i := range assertions {
		assertions[i].Message = r.Redact(assertions[i].Message)
	}
	result.Assertions = assertions
	return result
}

// credentialHeaders always carry secrets, whatever their value came from.
var credentialHeaders = map[string]bool{
	"authorization": true, "proxy-authorization": true, "cookie": true,
	"x-api-key": true, "api-key": true, "x-auth-token": true, "x-amz-security-token": true,
}

// MaskCredential hides a credential but keeps its scheme ("Bearer ••••••").
func MaskCredential(value string) string {
	if scheme, rest, ok := strings.Cut(value, " "); ok && rest != "" && len(scheme) <= 16 {
		return scheme + " " + redactedText
	}
	return redactedText
}

func (r *Runner) sentRequest(name, method, url string, headers map[string]string, body string, sensitive []string) *SentRequest {
	masked := make(map[string]string, len(headers))
	for k, v := range headers {
		hide := credentialHeaders[strings.ToLower(k)]
		for _, s := range sensitive {
			hide = hide || strings.EqualFold(s, k)
		}
		if hide {
			masked[k] = MaskCredential(v)
		} else {
			masked[k] = r.Redact(v)
		}
	}
	return &SentRequest{Name: name, Method: method, URL: r.Redact(url), Headers: masked, Body: r.Redact(body)}
}

func (r *Runner) warn(message string) {
	fmt.Fprintf(os.Stderr, "Warning: %s\n", message)
}
