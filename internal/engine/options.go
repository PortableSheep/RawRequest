// Package engine is the single execution path for outgoing requests. The
// desktop app, CLI, MCP server and load tests all send through Do, so auth,
// cookies, proxies, file bodies and non-HTTP protocols behave identically
// everywhere.
package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Options are the per-request transport settings declared with @directives in
// a .http file. Field names match the JSON the desktop frontend sends.
type Options struct {
	Timeout    int  `json:"timeout,omitempty"` // milliseconds
	NoRedirect bool `json:"noRedirect,omitempty"`
	Insecure   bool `json:"insecure,omitempty"`
	NoCookies  bool `json:"noCookies,omitempty"`
	// Proxy is a proxy URL, or "none" to bypass proxy environment variables.
	Proxy string `json:"proxy,omitempty"`
	CA    string `json:"ca,omitempty"`
	Cert  string `json:"cert,omitempty"`
	Key   string `json:"key,omitempty"`
	Proto string `json:"proto,omitempty"`
	// Auth is the tokenized @auth directive, e.g. ["bearer", "abc"].
	Auth []string `json:"auth,omitempty"`
	// BaseDir anchors relative file references (the .http file's directory).
	BaseDir string `json:"baseDir,omitempty"`
	// ReadFile replaces os.ReadFile for every file a request refers to, so a
	// host can restrict which files may be sent. Nil allows any file.
	ReadFile func(path string) ([]byte, error) `json:"-"`
}

// OptionsFromAny converts a decoded JSON options object into Options. Unknown
// or malformed values are ignored so an older frontend can't break a request.
func OptionsFromAny(raw any) Options {
	var opts Options
	if raw == nil {
		return opts
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return opts
	}
	_ = json.Unmarshal(data, &opts)
	return opts
}

// MapStrings returns a copy with fn applied to every user-supplied string, so
// callers can resolve {{placeholders}} inside directives.
func (o Options) MapStrings(fn func(string) string) Options {
	out := o
	out.Proxy, out.CA, out.Cert, out.Key, out.Proto = fn(o.Proxy), fn(o.CA), fn(o.Cert), fn(o.Key), fn(o.Proto)
	if o.Auth != nil {
		out.Auth = make([]string, len(o.Auth))
		for i, v := range o.Auth {
			out.Auth[i] = fn(v)
		}
	}
	return out
}

// read loads a file named in a request.
func (o Options) read(p string) ([]byte, error) {
	if o.ReadFile != nil {
		return o.ReadFile(o.path(p))
	}
	return os.ReadFile(o.path(p))
}

func (o Options) path(p string) string {
	if p == "" || filepath.IsAbs(p) || o.BaseDir == "" {
		return p
	}
	return filepath.Join(o.BaseDir, p)
}
