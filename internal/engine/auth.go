package engine

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// authSpec is a parsed @auth directive. Positional words and key=value pairs
// may be mixed: "@auth basic ada pw" or "@auth oauth2 client_id=x ...".
type authSpec struct {
	kind   string
	args   []string
	params map[string]string
}

var authParam = regexp.MustCompile(`^([a-z][a-z0-9_]*)=`)

func parseAuth(tokens []string) (authSpec, error) {
	spec := authSpec{params: map[string]string{}}
	if len(tokens) == 0 {
		return spec, nil
	}
	spec.kind = strings.ToLower(tokens[0])
	keyed := spec.kind == "oauth2" || spec.kind == "aws"
	for _, tok := range tokens[1:] {
		// Only schemes that document key=value get it; a basic password may
		// legitimately look like "a=b".
		if m := authParam.FindStringSubmatch(tok); keyed && m != nil {
			spec.params[m[1]] = tok[len(m[0]):]
			continue
		}
		spec.args = append(spec.args, tok)
	}
	need := func(n int, usage string) error {
		if len(spec.args) != n {
			return fmt.Errorf("@auth %s expects: @auth %s", spec.kind, usage)
		}
		return nil
	}
	switch spec.kind {
	case "none":
		return authSpec{}, nil
	case "basic", "digest":
		return spec, need(2, spec.kind+" <username> <password>")
	case "ntlm":
		return spec, need(2, `ntlm <username> <password> (username may be DOMAIN\user or user@domain)`)
	case "bearer":
		return spec, need(1, "bearer <token>")
	case "apikey":
		if len(spec.args) == 3 && (spec.args[2] == "query" || spec.args[2] == "header") {
			return spec, nil
		}
		return spec, need(2, "apikey <name> <value> [header|query]")
	case "aws":
		return spec, spec.require("access_key", "secret_key", "region", "service")
	case "oauth2":
		if spec.params["grant"] == "" {
			spec.params["grant"] = "client_credentials"
		}
		return spec, spec.validateOAuth()
	}
	return spec, fmt.Errorf("unknown @auth scheme %q (use basic, bearer, apikey, digest, ntlm, aws, oauth2 or none)", tokens[0])
}

func (a authSpec) require(keys ...string) error {
	for _, k := range keys {
		if a.params[k] == "" {
			return fmt.Errorf("@auth %s is missing %s=", a.kind, k)
		}
	}
	return nil
}

// prepare applies the scheme to the request and returns the names of headers
// that now hold credentials. Digest needs a server challenge first and is
// completed in doHTTP.
func (a authSpec) prepare(ctx context.Context, in *Input, body string, client *http.Client) ([]string, error) {
	switch a.kind {
	case "", "digest":
		return nil, nil
	case "ntlm":
		// The handshake happens in the transport; see ntlm.go.
		if err := a.useNTLM(in, client); err != nil {
			return nil, err
		}
	case "basic":
		setHeader(in.Headers, "Authorization", basicAuth(a.args[0], a.args[1]))
	case "bearer":
		setHeader(in.Headers, "Authorization", "Bearer "+a.args[0])
	case "apikey":
		if len(a.args) == 3 && a.args[2] == "query" {
			u, err := url.Parse(in.URL)
			if err != nil {
				return nil, err
			}
			pair := url.QueryEscape(a.args[0]) + "=" + url.QueryEscape(a.args[1])
			if u.RawQuery != "" {
				pair = u.RawQuery + "&" + pair
			}
			u.RawQuery = pair
			in.URL = u.String()
			return nil, nil
		}
		setHeader(in.Headers, a.args[0], a.args[1])
		return []string{a.args[0]}, nil
	case "aws":
		return a.signAWS(in, body, time.Now())
	case "oauth2":
		token, err := oauthToken(ctx, a, in, client)
		if err != nil {
			return nil, fmt.Errorf("OAuth2: %w", err)
		}
		setHeader(in.Headers, "Authorization", "Bearer "+token)
	}
	return []string{"Authorization"}, nil
}

func basicAuth(user, pass string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}

// normalizeAuthorization accepts the readable "Basic user pass" and
// "Basic user:pass" header forms other .http clients support. Neither a space
// nor a colon can occur in real Base64 credentials.
func normalizeAuthorization(headers map[string]string) {
	for k, v := range headers {
		if !strings.EqualFold(k, "Authorization") {
			continue
		}
		scheme, rest, ok := strings.Cut(strings.TrimSpace(v), " ")
		rest = strings.TrimSpace(rest)
		if !ok || !strings.EqualFold(scheme, "Basic") {
			return
		}
		if user, pass, ok := strings.Cut(rest, ":"); ok {
			headers[k] = basicAuth(user, pass)
		} else if user, pass, ok := strings.Cut(rest, " "); ok {
			headers[k] = basicAuth(user, strings.TrimSpace(pass))
		}
		return
	}
}

var challengeParam = regexp.MustCompile(`(\w+)=(?:"([^"]*)"|([^\s,]+))`)

func digestAuthorization(challenge string, a authSpec, method string, u *url.URL) (string, bool) {
	idx := strings.Index(strings.ToLower(challenge), "digest ")
	if idx < 0 {
		return "", false
	}
	p := map[string]string{}
	for _, m := range challengeParam.FindAllStringSubmatch(challenge[idx+7:], -1) {
		key := strings.ToLower(m[1])
		if _, dup := p[key]; !dup { // keep the first challenge's values
			p[key] = m[2] + m[3]
		}
	}
	algorithm := strings.ToUpper(p["algorithm"])
	hash := func(s string) string { sum := md5.Sum([]byte(s)); return hex.EncodeToString(sum[:]) }
	switch strings.TrimSuffix(algorithm, "-SESS") {
	case "", "MD5":
	case "SHA-256":
		hash = func(s string) string { sum := sha256.Sum256([]byte(s)); return hex.EncodeToString(sum[:]) }
	default:
		return "", false
	}
	user, pass, uri := a.args[0], a.args[1], u.RequestURI()
	cnonce, nc := randomToken(8), "00000001"
	ha1 := hash(user + ":" + p["realm"] + ":" + pass)
	if strings.HasSuffix(algorithm, "-SESS") {
		ha1 = hash(ha1 + ":" + p["nonce"] + ":" + cnonce)
	}
	ha2 := hash(method + ":" + uri)

	qop := ""
	for _, q := range strings.Split(p["qop"], ",") {
		if strings.TrimSpace(q) == "auth" {
			qop = "auth"
		}
	}
	if p["qop"] != "" && qop == "" {
		return "", false // auth-int only
	}
	response := hash(ha1 + ":" + p["nonce"] + ":" + ha2)
	if qop != "" {
		response = hash(strings.Join([]string{ha1, p["nonce"], nc, cnonce, qop, ha2}, ":"))
	}
	out := fmt.Sprintf(`Digest username="%s", realm="%s", nonce="%s", uri="%s", response="%s"`, user, p["realm"], p["nonce"], uri, response)
	if p["algorithm"] != "" {
		out += ", algorithm=" + p["algorithm"]
	}
	if p["opaque"] != "" {
		out += fmt.Sprintf(`, opaque="%s"`, p["opaque"])
	}
	if qop != "" {
		out += fmt.Sprintf(`, qop=%s, nc=%s, cnonce="%s"`, qop, nc, cnonce)
	}
	return out, true
}

func sha256Hex(s string) string { sum := sha256.Sum256([]byte(s)); return hex.EncodeToString(sum[:]) }

func hmacSHA256(key []byte, s string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(s))
	return h.Sum(nil)
}

// signAWS implements Signature Version 4.
func (a authSpec) signAWS(in *Input, body string, now time.Time) ([]string, error) {
	u, err := url.Parse(in.URL)
	if err != nil {
		return nil, err
	}
	if u.Host == "" {
		return nil, errors.New("AWS signing needs an absolute URL")
	}
	stamp := now.UTC().Format("20060102T150405Z")
	day := stamp[:8]
	payloadHash := sha256Hex(body)
	setHeader(in.Headers, "X-Amz-Date", stamp)
	sensitive := []string{"Authorization"}
	if t := a.params["session_token"]; t != "" {
		setHeader(in.Headers, "X-Amz-Security-Token", t)
		sensitive = append(sensitive, "X-Amz-Security-Token")
	}
	path := awsEscape(u.Path, true)
	if a.params["service"] == "s3" {
		setHeader(in.Headers, "X-Amz-Content-Sha256", payloadHash)
	} else {
		path = awsEscape(path, true) // every service but S3 encodes twice
	}
	if path == "" {
		path = "/"
	}

	signed := map[string]string{"host": u.Host}
	for k, v := range in.Headers {
		lower := strings.ToLower(k)
		if lower == "content-type" || strings.HasPrefix(lower, "x-amz-") {
			signed[lower] = strings.Join(strings.Fields(v), " ")
		}
	}
	names := make([]string, 0, len(signed))
	for k := range signed {
		names = append(names, k)
	}
	sort.Strings(names)
	var canonicalHeaders strings.Builder
	for _, k := range names {
		canonicalHeaders.WriteString(k + ":" + signed[k] + "\n")
	}
	signedNames := strings.Join(names, ";")

	var pairs []string
	for k, values := range u.Query() {
		for _, v := range values {
			pairs = append(pairs, awsEscape(k, false)+"="+awsEscape(v, false))
		}
	}
	sort.Strings(pairs)
	query := strings.Join(pairs, "&")
	u.RawQuery = query // send exactly what was signed
	in.URL = u.String()

	canonical := strings.Join([]string{in.Method, path, query, canonicalHeaders.String(), signedNames, payloadHash}, "\n")
	scope := strings.Join([]string{day, a.params["region"], a.params["service"], "aws4_request"}, "/")
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", stamp, scope, sha256Hex(canonical)}, "\n")
	key := hmacSHA256([]byte("AWS4"+a.params["secret_key"]), day)
	key = hmacSHA256(key, a.params["region"])
	key = hmacSHA256(key, a.params["service"])
	key = hmacSHA256(key, "aws4_request")
	setHeader(in.Headers, "Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		a.params["access_key"], scope, signedNames, hex.EncodeToString(hmacSHA256(key, toSign))))
	return sensitive, nil
}

func awsEscape(s string, keepSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_', c == '.', c == '~', c == '/' && keepSlash:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
