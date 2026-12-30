package engine

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func do(t *testing.T, in Input) Output {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := Do(ctx, in)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	return out
}

// echo answers with the request it received.
func echo(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.NewEncoder(w).Encode(map[string]any{"method": r.Method, "query": r.URL.RawQuery, "headers": r.Header, "body": string(body)})
	}))
	t.Cleanup(srv.Close)
	return srv
}

type echoed struct {
	Method, Query, Body string
	Headers             http.Header
}

func decode(t *testing.T, out Output) (e echoed) {
	t.Helper()
	if err := json.Unmarshal(out.ExecuteOutput.Body, &e); err != nil {
		t.Fatalf("decode %q: %v", out.ExecuteOutput.Body, err)
	}
	return e
}

func TestSimpleAuthSchemes(t *testing.T) {
	srv := echo(t)
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("ada:p=w"))
	for _, tc := range []struct {
		auth                []string
		header, want, query string
	}{
		{[]string{"basic", "ada", "p=w"}, "Authorization", basic, ""},
		{[]string{"bearer", "tok"}, "Authorization", "Bearer tok", ""},
		{[]string{"apikey", "X-Key", "k1"}, "X-Key", "k1", ""},
		{[]string{"apikey", "key", "a b", "query"}, "", "", "q=1&key=a+b"},
	} {
		got := decode(t, do(t, Input{Method: "GET", URL: srv.URL + "?q=1", Options: Options{Auth: tc.auth}}))
		if tc.header != "" && got.Headers.Get(tc.header) != tc.want {
			t.Errorf("%v: %s = %q, want %q", tc.auth, tc.header, got.Headers.Get(tc.header), tc.want)
		}
		if tc.query != "" && got.Query != tc.query {
			t.Errorf("%v: query = %q, want %q", tc.auth, got.Query, tc.query)
		}
	}
	for _, bad := range [][]string{{"basic", "ada"}, {"nope"}, {"aws", "region=x"}, {"oauth2", "grant=implicit"}} {
		if _, err := Do(context.Background(), Input{Method: "GET", URL: srv.URL, Options: Options{Auth: bad}}); err == nil {
			t.Errorf("%v: expected an error", bad)
		}
	}
}

func TestReadableBasicHeader(t *testing.T) {
	srv := echo(t)
	want := basicAuth("ada", "pw")
	for _, v := range []string{"Basic ada:pw", "Basic ada pw", want} {
		got := decode(t, do(t, Input{Method: "GET", URL: srv.URL, Headers: map[string]string{"Authorization": v}}))
		if got.Headers.Get("Authorization") != want {
			t.Errorf("%q sent as %q", v, got.Headers.Get("Authorization"))
		}
	}
}

// The "get-vanilla-query-order-key-case" and "get-vanilla" vectors from the
// AWS Signature Version 4 test suite.
func TestAWSSignatureVectors(t *testing.T) {
	spec, err := parseAuth([]string{"aws", "access_key=AKIDEXAMPLE", "secret_key=wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", "region=us-east-1", "service=service"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC)
	for rawURL, want := range map[string]string{
		"https://example.amazonaws.com/":                             "5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31",
		"https://example.amazonaws.com/?Param2=value2&Param1=value1": "b97d918cfa904a5beff61c982a1b6f458b799221646efd99d3219ec94cdf2500",
	} {
		in := Input{Method: "GET", URL: rawURL, Headers: map[string]string{}}
		if _, err := spec.signAWS(&in, "", at); err != nil {
			t.Fatal(err)
		}
		if got := in.Headers["Authorization"]; !strings.HasSuffix(got, "Signature="+want) {
			t.Errorf("%s: %s, want signature %s", rawURL, got, want)
		}
	}
}

func TestDigestAuth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("Authorization")
		if got == "" {
			w.Header().Set("WWW-Authenticate", `Digest realm="r", nonce="n", qop="auth,auth-int", algorithm=MD5, opaque="o"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		p := map[string]string{}
		for _, m := range challengeParam.FindAllStringSubmatch(got, -1) {
			p[m[1]] = m[2] + m[3]
		}
		sum := func(s string) string { return md5Hex(s) }
		want := sum(strings.Join([]string{sum("ada:r:pw"), "n", p["nc"], p["cnonce"], "auth", sum("GET:/x?a=1")}, ":"))
		if p["response"] != want || p["opaque"] != "o" {
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer srv.Close()
	out := do(t, Input{Method: "GET", URL: srv.URL + "/x?a=1", Options: Options{Auth: []string{"digest", "ada", "pw"}}})
	if out.StatusCode != 200 {
		t.Fatalf("status %d", out.StatusCode)
	}
}

func TestOAuthClientCredentialsIsCachedAndRefreshed(t *testing.T) {
	ClearOAuthTokens()
	var grants []string
	expires := 3600
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		user, pass, _ := r.BasicAuth()
		if user != "id" || pass != "s" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		grants = append(grants, r.Form.Get("grant_type"))
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "T", "refresh_token": "R", "expires_in": expires})
	})
	mux.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, r.Header.Get("Authorization")) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	in := Input{Method: "GET", URL: srv.URL + "/api", Options: Options{Auth: []string{"oauth2", "token_url=" + srv.URL + "/token", "client_id=id", "client_secret=s"}}}
	for i := 0; i < 2; i++ {
		if out := do(t, in); string(out.ExecuteOutput.Body) != "Bearer T" {
			t.Fatalf("sent %q", out.ExecuteOutput.Body)
		}
	}
	if strings.Join(grants, ",") != "client_credentials" {
		t.Fatalf("token should be cached, grants = %v", grants)
	}
	ClearOAuthTokens()
	expires = 1
	do(t, in)
	do(t, in)
	if grants[len(grants)-1] != "refresh_token" {
		t.Fatalf("expired token should be refreshed, grants = %v", grants)
	}
}

func TestOAuthAuthorizationCodeUsesPKCE(t *testing.T) {
	ClearOAuthTokens()
	var challenge string
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("code") != "C" || s256(r.Form.Get("code_verifier")) != challenge {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"access_token":"T"}`)
	})
	mux.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, r.Header.Get("Authorization")) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	in := Input{Method: "GET", URL: srv.URL + "/api", Options: Options{Auth: []string{"oauth2", "grant=authorization_code", "auth_url=https://login.example/authorize", "token_url=" + srv.URL + "/token", "client_id=id"}}}
	if _, err := Do(context.Background(), in); err == nil {
		t.Fatal("expected an error without a browser")
	}
	in.OpenBrowser = func(raw string) error {
		u, _ := url.Parse(raw)
		q := u.Query()
		challenge = q.Get("code_challenge")
		go func() {
			if resp, err := http.Get(q.Get("redirect_uri") + "?state=wrong&code=EVIL"); err == nil {
				resp.Body.Close()
			}
			if resp, err := http.Get(q.Get("redirect_uri") + "?code=C&state=" + url.QueryEscape(q.Get("state"))); err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}
	if out := do(t, in); string(out.ExecuteOutput.Body) != "Bearer T" {
		t.Fatalf("sent %q", out.ExecuteOutput.Body)
	}
}

func TestCookiesAndRedirects(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "sid", Value: "1"})
		http.Redirect(w, r, "/me", http.StatusFound)
	})
	mux.HandleFunc("/me", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, r.Header.Get("Cookie")) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	jar := NewCookieJar()

	out := do(t, Input{Method: "GET", URL: srv.URL + "/login", Jar: jar})
	if string(out.ExecuteOutput.Body) != "sid=1" || len(out.Redirects) != 1 || out.Redirects[0].Status != 302 {
		t.Fatalf("body %q, redirects %+v", out.ExecuteOutput.Body, out.Redirects)
	}
	if list := jar.List(); len(list) != 1 || list[0].Name != "sid" {
		t.Fatalf("jar = %+v", list)
	}
	if out := do(t, Input{Method: "GET", URL: srv.URL + "/me", Jar: jar, Options: Options{NoCookies: true}}); len(out.ExecuteOutput.Body) != 0 {
		t.Fatalf("@no-cookies sent %q", out.ExecuteOutput.Body)
	}
	if out := do(t, Input{Method: "GET", URL: srv.URL + "/login", Options: Options{NoRedirect: true}}); out.StatusCode != 302 {
		t.Fatalf("@no-redirect status %d", out.StatusCode)
	}
	jar.Clear()
	if out := do(t, Input{Method: "GET", URL: srv.URL + "/me", Jar: jar}); len(out.ExecuteOutput.Body) != 0 {
		t.Fatalf("cleared jar sent %q", out.ExecuteOutput.Body)
	}
}

func TestCrossHostRedirectDropsAPIKeyAndChecksURL(t *testing.T) {
	target := echo(t)
	from := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer from.Close()
	in := Input{Method: "GET", URL: from.URL, Options: Options{Auth: []string{"apikey", "X-Key", "secret"}}}
	if got := decode(t, do(t, in)); got.Headers.Get("X-Key") != "" {
		t.Fatal("API key followed a redirect to another host")
	}
	allowed, _ := url.Parse(from.URL)
	in.CheckURL = func(u *url.URL) error {
		if u.Host != allowed.Host {
			return io.ErrClosedPipe
		}
		return nil
	}
	if _, err := Do(context.Background(), in); err == nil {
		t.Fatal("CheckURL should apply to redirect hops")
	}
}

func TestProxyAndCustomCA(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "via "+r.URL.Host) }))
	defer proxy.Close()
	if out := do(t, Input{Method: "GET", URL: "http://api.invalid/", Options: Options{Proxy: proxy.URL}}); string(out.ExecuteOutput.Body) != "via api.invalid" {
		t.Fatalf("got %q", out.ExecuteOutput.Body)
	}

	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer secure.Close()
	dir := t.TempDir()
	block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: secure.Certificate().Raw})
	if err := os.WriteFile(filepath.Join(dir, "ca.pem"), block, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := tlsConfig(Options{CA: "ca.pem", BaseDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	cfg.ServerName = "example.com" // named in httptest's certificate
	conn, err := tls.Dial("tcp", secure.Listener.Addr().String(), cfg)
	if err != nil {
		t.Fatalf("custom CA not trusted: %v", err)
	}
	conn.Close()
}

func TestBodies(t *testing.T) {
	srv := echo(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "p.json"), []byte(`{"a":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := Options{BaseDir: dir}
	if got := decode(t, do(t, Input{Method: "POST", URL: srv.URL, Body: "< ./p.json", Options: opts})); got.Body != `{"a":1}` {
		t.Errorf("file body = %q", got.Body)
	}
	if _, err := Do(context.Background(), Input{Method: "POST", URL: srv.URL, Body: "< ./missing", Options: opts}); err == nil {
		t.Error("missing file should fail")
	}
	multipart := "--b\nContent-Disposition: form-data; name=\"f\"; filename=\"p.json\"\n\n< ./p.json\n--b--"
	got := decode(t, do(t, Input{Method: "POST", URL: srv.URL, Body: multipart, Options: opts, Headers: map[string]string{"Content-Type": "multipart/form-data; boundary=b"}}))
	if want := "--b\r\nContent-Disposition: form-data; name=\"f\"; filename=\"p.json\"\r\n\r\n{\"a\":1}\r\n--b--\r\n"; got.Body != want {
		t.Errorf("multipart = %q", got.Body)
	}
}

func TestGraphQL(t *testing.T) {
	srv := echo(t)
	for body, want := range map[string]string{
		"query { me { id } }":                     `{"query":"query { me { id } }"}`,
		"query Q($i: ID) { a }\n\n{\"i\": \"1\"}": `{"query":"query Q($i: ID) { a }","variables":{"i":"1"}}`,
		`{"query":"{ me }"}`:                      `{"query":"{ me }"}`,
	} {
		got := decode(t, do(t, Input{Method: "GRAPHQL", URL: srv.URL, Body: body}))
		if got.Method != "POST" || got.Body != want || got.Headers.Get("Content-Type") != "application/json" {
			t.Errorf("%q sent as %s %q (%s)", body, got.Method, got.Body, got.Headers.Get("Content-Type"))
		}
	}
}

func TestStreamingReportsChunksAndSurvivesTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: one\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	var kinds []string
	out := do(t, Input{Method: "GET", URL: srv.URL, Options: Options{Timeout: 300}, OnStream: func(m StreamMessage) { kinds = append(kinds, m.Kind) }})
	if string(out.ExecuteOutput.Body) != "data: one\n\n" || strings.Join(kinds, ",") != "open,chunk,close" {
		t.Fatalf("body %q, events %v", out.ExecuteOutput.Body, kinds)
	}
}

func TestWebSocket(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			kind, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			_ = conn.WriteMessage(kind, append([]byte("re:"), data...))
		}
	}))
	defer srv.Close()
	transcript := func(out Output) string {
		var msgs []StreamMessage
		_ = json.Unmarshal(out.ExecuteOutput.Body, &msgs)
		var parts []string
		for _, m := range msgs {
			if m.Kind == "in" || m.Kind == "out" {
				parts = append(parts, m.Kind+" "+m.Data)
			}
		}
		return strings.Join(parts, "|")
	}
	got := transcript(do(t, Input{Method: "WS", URL: strings.Replace(srv.URL, "http", "ws", 1), Body: "a\n===\nb"}))
	if !strings.Contains(got, "out a") || !strings.Contains(got, "in re:b") {
		t.Fatalf("transcript %q", got)
	}

	// A live session outlives the request timeout.
	outgoing := make(chan string)
	go func() {
		time.Sleep(400 * time.Millisecond)
		outgoing <- "late"
		time.Sleep(200 * time.Millisecond)
		close(outgoing)
	}()
	got = transcript(do(t, Input{Method: "WS", URL: srv.URL, Outgoing: outgoing, Options: Options{Timeout: 200}}))
	if got != "out late|in re:late" {
		t.Fatalf("live transcript %q", got)
	}
}

func TestOAuthTokenRedirectsAreChecked(t *testing.T) {
	reached := false
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		_, _ = io.WriteString(w, `{"access_token":"t"}`)
	}))
	defer elsewhere.Close()
	from := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL, http.StatusTemporaryRedirect)
	}))
	defer from.Close()
	allowed := strings.TrimPrefix(from.URL, "http://")
	for method, target := range map[string]string{
		"GET": from.URL, "WEBSOCKET": "ws://" + allowed, "GRPC": "grpc://" + allowed + "/a.B/C",
	} {
		ClearOAuthTokens()
		_, err := Do(context.Background(), Input{
			Method: method, URL: target,
			Options: Options{Timeout: 3000, Auth: []string{"oauth2", "grant=client_credentials", "token_url=" + from.URL, "client_id=a", "client_secret=b"}},
			CheckURL: func(u *url.URL) error {
				if u.Host != allowed {
					return fmt.Errorf("host %s refused", u.Host)
				}
				return nil
			},
		})
		if err == nil || !strings.Contains(err.Error(), "refused") || reached {
			t.Errorf("%s: err %v, reached %v", method, err, reached)
		}
	}
}

func TestStreamKeepsCharactersWholeAndReportsLostConnection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Content-Length", "100") // more than is sent
		for _, part := range []string{"a\xe2", "\x82", "\xacb\xff", "\xf0\x9f"} {
			_, _ = io.WriteString(w, part)
			w.(http.Flusher).Flush()
			time.Sleep(30 * time.Millisecond)
		}
	}))
	defer srv.Close()
	var events []StreamMessage
	_, err := Do(context.Background(), Input{Method: "GET", URL: srv.URL, OnStream: func(m StreamMessage) { events = append(events, m) }})
	if err == nil {
		t.Fatal("a cut-off response should fail")
	}
	text := ""
	for _, e := range events {
		if e.Kind == "chunk" {
			text += e.Data + "|"
		}
	}
	if text != "a|€b\xff|" {
		t.Errorf("chunks %q", text)
	}
	if last := events[len(events)-1]; last.Kind != "close" || !strings.Contains(last.Data, "connection lost") {
		t.Errorf("last event %+v", last)
	}
}
