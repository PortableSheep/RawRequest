package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

// loadBody expands "< ./file" references. A body that is only a reference is
// replaced by the file; in multipart bodies each reference line is replaced
// and the surrounding lines get the CRLF endings multipart requires.
func loadBody(body, contentType string, opts Options) (string, error) {
	trimmed := strings.TrimSpace(body)
	if path, ok := fileReference(trimmed); ok && !strings.Contains(trimmed, "\n") {
		return readRef(path, opts)
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "multipart/") {
		return body, nil
	}

	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	for i, line := range lines {
		if path, ok := fileReference(strings.TrimSpace(line)); ok {
			data, err := readRef(path, opts)
			if err != nil {
				return "", err
			}
			lines[i] = data
		}
	}
	out := strings.Join(lines, "\r\n")
	if !strings.HasSuffix(out, "\r\n") {
		out += "\r\n"
	}
	return out, nil
}

func fileReference(line string) (string, bool) {
	path, ok := strings.CutPrefix(line, "< ")
	path = strings.TrimSpace(path)
	if !ok || path == "" || strings.HasPrefix(path, "{") {
		return "", false
	}
	return path, true
}

func readRef(path string, opts Options) (string, error) {
	data, err := os.ReadFile(opts.path(path))
	if err != nil {
		return "", fmt.Errorf("cannot read body file: %w", err)
	}
	return string(data), nil
}

// applyGraphQL turns a GRAPHQL request (or one tagged X-REQUEST-TYPE:
// GraphQL) into the JSON POST that GraphQL servers expect. The body is the
// query, optionally followed by a blank line and a JSON variables object.
func applyGraphQL(in *Input) error {
	tagged := strings.EqualFold(headerValue(in.Headers, "X-REQUEST-TYPE"), "GraphQL")
	if in.Method != "GRAPHQL" && !tagged {
		return nil
	}
	for k := range in.Headers {
		if strings.EqualFold(k, "X-REQUEST-TYPE") {
			delete(in.Headers, k)
		}
	}
	in.Method = "POST"
	// Already the JSON payload GraphQL servers expect: send it as written.
	var ready struct{ Query *string }
	if json.Unmarshal([]byte(in.Body), &ready) == nil && ready.Query != nil {
		if headerValue(in.Headers, "Content-Type") == "" {
			setHeader(in.Headers, "Content-Type", "application/json")
		}
		return nil
	}
	query, variables := splitGraphQL(in.Body)
	if query == "" {
		return errors.New("GraphQL request has no query")
	}
	payload := map[string]any{"query": query}
	if variables != nil {
		payload["variables"] = variables
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	in.Body = string(data)
	setHeader(in.Headers, "Content-Type", "application/json")
	return nil
}

func splitGraphQL(body string) (string, json.RawMessage) {
	body = strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n"))
	// Try each blank-line boundary; the first tail that is a JSON object is
	// the variables block (GraphQL selection sets never parse as JSON).
	for offset := 0; ; {
		idx := strings.Index(body[offset:], "\n\n")
		if idx < 0 {
			return body, nil
		}
		at := offset + idx
		tail := strings.TrimSpace(body[at:])
		if strings.HasPrefix(tail, "{") && json.Valid([]byte(tail)) {
			return strings.TrimSpace(body[:at]), json.RawMessage(tail)
		}
		offset = at + 2
	}
}
