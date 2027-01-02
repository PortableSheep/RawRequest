package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"rawrequest/internal/engine"
	sh "rawrequest/internal/scripthelpers"
)

// readModule loads a file for a script's require(). Paths are relative to
// the request file, and where the host limits file access (MCP) that limit
// applies here too.
func (r *Runner) readModule(path string) (string, error) {
	if r.baseDir == "" {
		return "", errors.New("save the file first: require() loads files relative to it")
	}
	full := filepath.Join(r.baseDir, filepath.FromSlash(path))
	read := r.transport.Options.ReadFile
	if read == nil {
		read = os.ReadFile
	}
	data, err := read(full)
	return string(data), err
}

// sendFromScript performs a request for a script's sendRequest(). It shares
// the run's cookies, destination checks and default timeout, and resolves
// {{placeholders}} like a request in the file.
func (r *Runner) sendFromScript(request map[string]interface{}, responses map[string]map[string]interface{}) (map[string]interface{}, error) {
	text := func(key string) string {
		s, _ := request[key].(string)
		return s
	}
	req := Request{Method: strings.ToUpper(text("method")), URL: text("url"), Headers: sh.ToStringMap(request["headers"])}
	if req.URL == "" {
		return nil, errors.New("no url")
	}
	switch body := request["body"].(type) {
	case nil:
	case string:
		req.Body = body
	default:
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		req.Body = string(data)
		if headerNamed(req.Headers, "Content-Type") == "" {
			if req.Headers == nil {
				req.Headers = map[string]string{}
			}
			req.Headers["Content-Type"] = "application/json"
		}
	}
	if req.Method == "" {
		req.Method = "GET"
		if req.Body != "" {
			req.Method = "POST"
		}
	}
	switch req.Method {
	case "WEBSOCKET", "WS", "GRPC":
		return nil, fmt.Errorf("%s cannot be sent from a script", req.Method)
	}
	if req.Headers == nil {
		req.Headers = map[string]string{}
	}

	// Earlier responses are available, as they are to the request itself.
	in := r.resolveRequest(req, func(s string) string { return r.resolve(s, responses) })
	in.OnStream, in.Outgoing, in.ReadBody = nil, nil, nil
	if err := checkResolved(in); err != nil {
		return nil, err
	}
	out, err := engine.Do(r.ctx, in)
	if err != nil {
		message, _ := r.describeError(err, in.Options.Timeout)
		return nil, errors.New(message)
	}
	body := string(out.ExecuteOutput.Body)
	response := map[string]interface{}{
		"status": out.StatusCode, "statusText": out.StatusText, "headers": out.ResponseHeaders,
		"body": body, "text": body, "responseTime": out.Timing.Total, "size": out.Size,
	}
	var parsed interface{}
	if json.Unmarshal(out.ExecuteOutput.Body, &parsed) == nil {
		response["json"] = parsed
	}
	return response, nil
}

func headerNamed(headers map[string]string, name string) string {
	for k, v := range headers {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}
