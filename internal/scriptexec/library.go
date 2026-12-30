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

	tpl "rawrequest/internal/templating"

	"github.com/dop251/goja"
)

//go:embed prelude.js
var preludeSource string

var prelude = goja.MustCompile("prelude.js", preludeSource, true)

// The prelude is only loaded for scripts that mention something it defines.
var usesPrelude = regexp.MustCompile(`\b(pm|postman|bru|client|test|expect|res|req)\b`)

func installLibrary(vm *goja.Runtime, script string) {
	_ = vm.Set("btoa", func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) })
	_ = vm.Set("atob", func(s string) string {
		data, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			panic(vm.NewTypeError("atob: invalid Base64"))
		}
		return string(data)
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
