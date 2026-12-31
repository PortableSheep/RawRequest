package engine

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const oauthLoginTimeout = 3 * time.Minute

type oauthEntry struct {
	access  string
	refresh string
	expires time.Time
}

// Tokens live only in memory: they are never written to disk or history.
var oauthCache = struct {
	sync.Mutex
	entries map[string]oauthEntry
}{entries: map[string]oauthEntry{}}

// ClearOAuthTokens forgets every cached token.
func ClearOAuthTokens() {
	oauthCache.Lock()
	defer oauthCache.Unlock()
	oauthCache.entries = map[string]oauthEntry{}
}

func (a authSpec) validateOAuth() error {
	switch a.params["grant"] {
	case "client_credentials":
		return a.require("token_url", "client_id", "client_secret")
	case "password":
		return a.require("token_url", "client_id", "username", "password")
	case "authorization_code":
		return a.require("auth_url", "token_url", "client_id")
	}
	return fmt.Errorf("unsupported OAuth2 grant %q (use client_credentials, password or authorization_code)", a.params["grant"])
}

func (a authSpec) cacheKey() string {
	keys := make([]string, 0, len(a.params))
	for k := range a.params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		fmt.Fprintf(h, "%q=%q;", k, a.params[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}

func oauthToken(ctx context.Context, a authSpec, in *Input, client *http.Client) (string, error) {
	key := a.cacheKey()
	oauthCache.Lock()
	cached, ok := oauthCache.entries[key]
	oauthCache.Unlock()
	if ok && (cached.expires.IsZero() || time.Until(cached.expires) > 30*time.Second) {
		return cached.access, nil
	}

	// Token calls share TLS/proxy settings but not cookies. Only HTTP requests
	// bring their own redirect rules; the others still need CheckURL per hop.
	redirects := client.CheckRedirect
	if redirects == nil {
		redirects = in.checkHop
	}
	tokenClient := &http.Client{Transport: client.Transport, CheckRedirect: redirects, Timeout: 30 * time.Second}

	var entry oauthEntry
	var err error
	if ok && cached.refresh != "" {
		entry, err = a.exchange(ctx, in, tokenClient, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {cached.refresh}})
		if err == nil && entry.refresh == "" {
			entry.refresh = cached.refresh
		}
	}
	if entry.access == "" {
		form := url.Values{"grant_type": {a.params["grant"]}}
		switch a.params["grant"] {
		case "password":
			form.Set("username", a.params["username"])
			form.Set("password", a.params["password"])
		case "authorization_code":
			if form, err = a.interactiveLogin(ctx, in); err != nil {
				return "", err
			}
		}
		if a.params["grant"] != "authorization_code" {
			for _, k := range []string{"scope", "audience", "resource"} {
				if v := a.params[k]; v != "" {
					form.Set(k, v)
				}
			}
		}
		if entry, err = a.exchange(ctx, in, tokenClient, form); err != nil {
			return "", err
		}
	}
	oauthCache.Lock()
	oauthCache.entries[key] = entry
	oauthCache.Unlock()
	return entry.access, nil
}

func (a authSpec) exchange(ctx context.Context, in *Input, client *http.Client, form url.Values) (oauthEntry, error) {
	var entry oauthEntry
	target, err := url.Parse(a.params["token_url"])
	if err != nil {
		return entry, err
	}
	if in.CheckURL != nil {
		if err := in.CheckURL(target); err != nil {
			return entry, err
		}
	}
	inBody := a.params["client_auth"] == "body" || a.params["client_secret"] == ""
	if inBody {
		form.Set("client_id", a.params["client_id"])
		if s := a.params["client_secret"]; s != "" {
			form.Set("client_secret", s)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return entry, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if !inBody {
		req.SetBasicAuth(url.QueryEscape(a.params["client_id"]), url.QueryEscape(a.params["client_secret"]))
	}
	resp, err := client.Do(req)
	if err != nil {
		return entry, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return entry, err
	}
	var payload struct {
		AccessToken  string      `json:"access_token"`
		RefreshToken string      `json:"refresh_token"`
		ExpiresIn    json.Number `json:"expires_in"`
		Error        string      `json:"error"`
		Description  string      `json:"error_description"`
	}
	_ = json.Unmarshal(data, &payload)
	if payload.AccessToken == "" {
		detail := strings.TrimSpace(payload.Error + " " + payload.Description)
		if detail == "" {
			detail = "the response has no access_token"
		}
		return entry, fmt.Errorf("token endpoint returned %s: %s", resp.Status, detail)
	}
	entry.access, entry.refresh = payload.AccessToken, payload.RefreshToken
	if secs, err := payload.ExpiresIn.Float64(); err == nil && secs > 0 {
		entry.expires = time.Now().Add(time.Duration(secs) * time.Second)
	}
	return entry, nil
}

// interactiveLogin runs the authorization-code flow with PKCE, receiving the
// code on a loopback listener, and returns the form for the token exchange.
func (a authSpec) interactiveLogin(ctx context.Context, in *Input) (url.Values, error) {
	if in.OpenBrowser == nil {
		return nil, errors.New("grant=authorization_code needs a browser login, which only the desktop app supports")
	}
	authURL, err := url.Parse(a.params["auth_url"])
	if err != nil || (authURL.Scheme != "https" && authURL.Scheme != "http") {
		return nil, fmt.Errorf("invalid auth_url %q", a.params["auth_url"])
	}
	port := a.params["callback_port"]
	if port == "" {
		port = "0"
	}
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		return nil, fmt.Errorf("cannot listen for the login callback: %w", err)
	}
	redirect := fmt.Sprintf("http://127.0.0.1:%d/callback", listener.Addr().(*net.TCPAddr).Port)
	state, verifier := randomToken(24), randomToken(48)
	challenge := sha256.Sum256([]byte(verifier))

	q := authURL.Query()
	q.Set("response_type", "code")
	q.Set("client_id", a.params["client_id"])
	q.Set("redirect_uri", redirect)
	q.Set("state", state)
	q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(challenge[:]))
	q.Set("code_challenge_method", "S256")
	for _, k := range []string{"scope", "audience"} {
		if v := a.params[k]; v != "" {
			q.Set(k, v)
		}
	}
	authURL.RawQuery = q.Encode()

	type result struct {
		code string
		err  error
	}
	done := make(chan result, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		got := r.URL.Query()
		if got.Get("state") != state {
			http.Error(w, "State mismatch.", http.StatusBadRequest)
			return
		}
		res := result{code: got.Get("code")}
		if res.code == "" {
			res.err = fmt.Errorf("login failed: %s %s", got.Get("error"), got.Get("error_description"))
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "Login received. You can close this tab and return to RawRequest.")
		select {
		case done <- res:
		default:
		}
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(listener) }()
	defer func() {
		stop, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Shutdown(stop)
	}()

	if err := in.OpenBrowser(authURL.String()); err != nil {
		return nil, fmt.Errorf("cannot open the browser: %w", err)
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(oauthLoginTimeout):
		return nil, errors.New("timed out waiting for the browser login")
	case res := <-done:
		if res.err != nil {
			return nil, res.err
		}
		return url.Values{
			"grant_type": {"authorization_code"}, "code": {res.code},
			"redirect_uri": {redirect}, "code_verifier": {verifier},
		}, nil
	}
}

func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
