package scriptexec

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"hash"
	"regexp"
	"strings"

	tpl "rawrequest/internal/templating"

	"github.com/dop251/goja"
)

//go:embed prelude.js
var preludeSource string

var prelude = goja.MustCompile("prelude.js", preludeSource, true)

// pendingTests is the prelude's list of tests that have not settled.
const pendingTests = "__pendingTests"

// The prelude is only loaded for scripts that mention something it defines.
var usesPrelude = regexp.MustCompile(`\b(pm|postman|bru|client|test|expect|res|req)\b`)

func installLibrary(vm *goja.Runtime, script string) {
	// As in browsers, both treat each character as one byte.
	_ = vm.Set("btoa", func(s string) string {
		data := make([]byte, 0, len(s))
		for _, r := range s {
			if r > 0xFF {
				panic(vm.NewTypeError("btoa: the text has characters outside Latin1"))
			}
			data = append(data, byte(r))
		}
		return base64.StdEncoding.EncodeToString(data)
	})
	_ = vm.Set("atob", func(s string) string {
		s = strings.Join(strings.Fields(s), "")
		if len(s)%4 == 0 {
			s = strings.TrimSuffix(strings.TrimSuffix(s, "="), "=")
		}
		data, err := base64.RawStdEncoding.DecodeString(s)
		if err != nil {
			panic(vm.NewTypeError("atob: invalid Base64"))
		}
		chars := make([]rune, len(data))
		for i, b := range data {
			chars[i] = rune(b)
		}
		return string(chars)
	})
	digest := func(newHash func() hash.Hash) func(string) string {
		return func(s string) string {
			h := newHash()
			h.Write([]byte(s))
			return hex.EncodeToString(h.Sum(nil))
		}
	}
	_ = vm.Set("crypto", map[string]any{
		"md5":        digest(md5.New),
		"sha1":       digest(sha1.New),
		"sha256":     digest(sha256.New),
		"sha512":     digest(sha512.New),
		"randomUUID": func() string { return tpl.ResolveDynamic("{{$uuid}}") },
		"hmacSha256": func(key, message string) string {
			h := hmac.New(sha256.New, []byte(key))
			h.Write([]byte(message))
			return hex.EncodeToString(h.Sum(nil))
		},
	})
	if usesPrelude.MatchString(script) {
		_, _ = vm.RunProgram(prelude)
	}
}
