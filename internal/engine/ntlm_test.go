package engine

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"unicode/utf16"

	"golang.org/x/crypto/md4" //nolint:staticcheck // NTLM is defined in terms of MD4
)

func utf16le(s string) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, utf16.Encode([]rune(s)))
	return b.Bytes()
}

// ntlmField reads the variable-length field whose descriptor is at off.
func ntlmField(msg []byte, off int) []byte {
	if len(msg) < off+8 {
		return nil
	}
	n, at := int(binary.LittleEndian.Uint16(msg[off:])), int(binary.LittleEndian.Uint32(msg[off+4:]))
	if at+n > len(msg) {
		return nil
	}
	return msg[at : at+n]
}

func utf16leString(b []byte) string {
	u := make([]uint16, len(b)/2)
	_ = binary.Read(bytes.NewReader(b), binary.LittleEndian, &u)
	return string(utf16.Decode(u))
}

type ntlmHit struct {
	Type   uint32 // 0 when the request carried no NTLM message
	Conn   string
	Body   string
	Cookie string
	Proto  string
}

// ntlmServer is an HTTP server that runs the real NTLMv2 handshake: it issues
// a random challenge per connection and checks the NT response against the
// password, as a domain controller would.
type ntlmServer struct {
	*httptest.Server
	scheme   string // NTLM or Negotiate
	password string
	// closeAfterChallenge makes the server drop the connection after the
	// challenge, which breaks NTLM.
	closeAfterChallenge bool

	mu         sync.Mutex
	hits       []ntlmHit
	challenges map[string][]byte // by connection
	user       string            // as authenticated
	domain     string
}

var ntlmTargetInfo = func() []byte {
	var b bytes.Buffer
	name := utf16le("CORP")
	_ = binary.Write(&b, binary.LittleEndian, []uint16{2, uint16(len(name))}) // MsvAvNbDomainName
	b.Write(name)
	_ = binary.Write(&b, binary.LittleEndian, []uint16{0, 0}) // MsvAvEOL
	return b.Bytes()
}()

func ntlmType2(challenge []byte) []byte {
	const flags = 0x1 | 0x4 | 0x200 | 0x8000 | 0x10000 | 0x80000 | 0x800000 // unicode, NTLM, extended security, target info
	target := utf16le("CORP")
	var b bytes.Buffer
	b.WriteString("NTLMSSP\x00")
	put := func(v any) { _ = binary.Write(&b, binary.LittleEndian, v) }
	put(uint32(2))
	put(uint16(len(target)))
	put(uint16(len(target)))
	put(uint32(48))
	put(uint32(flags))
	b.Write(challenge)
	b.Write(make([]byte, 8))
	put(uint16(len(ntlmTargetInfo)))
	put(uint16(len(ntlmTargetInfo)))
	put(uint32(48 + len(target)))
	b.Write(target)
	b.Write(ntlmTargetInfo)
	return b.Bytes()
}

func newNTLMServer(t *testing.T, scheme, password string, tlsH2 bool) *ntlmServer {
	t.Helper()
	s := &ntlmServer{scheme: scheme, password: password, challenges: map[string][]byte{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/open", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.record(r, 0, string(body))
		_, _ = io.WriteString(w, "open:"+string(body))
	})
	mux.HandleFunc("/", s.handle)
	s.Server = httptest.NewUnstartedServer(mux)
	if tlsH2 {
		s.EnableHTTP2 = true
		s.StartTLS()
	} else {
		s.Start()
	}
	t.Cleanup(s.Close)
	return s
}

func (s *ntlmServer) record(r *http.Request, kind uint32, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hits = append(s.hits, ntlmHit{Type: kind, Conn: r.RemoteAddr, Body: body, Cookie: r.Header.Get("Cookie"), Proto: r.Proto})
}

func (s *ntlmServer) types() (out []uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range s.hits {
		out = append(out, h.Type)
	}
	return out
}

func (s *ntlmServer) handle(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	deny := func(challenge string) {
		w.Header().Set("WWW-Authenticate", strings.TrimSpace(s.scheme+" "+challenge))
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "denied")
	}
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	msg, err := base64.StdEncoding.DecodeString(token)
	if scheme != s.scheme || err != nil || len(msg) < 12 || string(msg[:8]) != "NTLMSSP\x00" {
		s.record(r, 0, string(body))
		deny("")
		return
	}
	kind := binary.LittleEndian.Uint32(msg[8:])
	s.record(r, kind, string(body))
	switch kind {
	case 1:
		challenge := make([]byte, 8)
		_, _ = rand.Read(challenge)
		s.mu.Lock()
		s.challenges[r.RemoteAddr] = challenge
		s.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "affinity", Value: "node7", Path: "/"})
		if s.closeAfterChallenge {
			w.Header().Set("Connection", "close")
		}
		deny(base64.StdEncoding.EncodeToString(ntlmType2(challenge)))
	case 3:
		s.mu.Lock()
		challenge := s.challenges[r.RemoteAddr] // only the challenged connection may answer
		delete(s.challenges, r.RemoteAddr)
		s.mu.Unlock()
		nt := ntlmField(msg, 20)
		domain, user := utf16leString(ntlmField(msg, 28)), utf16leString(ntlmField(msg, 36))
		if challenge == nil || len(nt) < 16 {
			deny("")
			return
		}
		hash := md4.New()
		hash.Write(utf16le(s.password))
		v2 := hmac.New(md5.New, hash.Sum(nil))
		v2.Write(utf16le(strings.ToUpper(user) + domain))
		proof := hmac.New(md5.New, v2.Sum(nil))
		proof.Write(challenge)
		proof.Write(nt[16:])
		if !hmac.Equal(proof.Sum(nil), nt[:16]) {
			deny("")
			return
		}
		s.mu.Lock()
		s.user, s.domain = user, domain
		s.mu.Unlock()
		if r.URL.Path == "/hop" {
			http.Redirect(w, r, "/landed", http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, "hello "+user+":"+string(body))
	default:
		deny("")
	}
}

func ntlmAuth(user, pass string) Options {
	return Options{Auth: []string{"ntlm", user, pass}}
}

func TestNTLMHandshake(t *testing.T) {
	srv := newNTLMServer(t, "NTLM", "s3cr3t pw", false)
	jar, _ := cookiejar.New(nil)
	out := do(t, Input{Method: "POST", URL: srv.URL + "/api", Body: `{"a":1}`, Jar: jar, Options: ntlmAuth(`CORP\ada`, "s3cr3t pw")})
	if out.StatusCode != 200 || string(out.ExecuteOutput.Body) != `hello ada:{"a":1}` {
		t.Fatalf("status %d body %q", out.StatusCode, out.ExecuteOutput.Body)
	}
	if len(srv.hits) != 2 || srv.hits[0].Type != 1 || srv.hits[1].Type != 3 {
		t.Fatalf("expected a negotiate then an authenticate message, got %+v", srv.hits)
	}
	if srv.hits[0].Conn != srv.hits[1].Conn {
		t.Fatalf("the two legs used different connections: %+v", srv.hits)
	}
	if srv.hits[1].Body != `{"a":1}` {
		t.Fatalf("body was not replayed on the authenticated leg: %q", srv.hits[1].Body)
	}
	if srv.user != "ada" || srv.domain != "CORP" {
		t.Fatalf("authenticated as %q in %q", srv.user, srv.domain)
	}
	if srv.hits[1].Cookie != "affinity=node7" {
		t.Fatalf("a cookie set with the challenge should be sent back, got %q", srv.hits[1].Cookie)
	}
	u, _ := url.Parse(srv.URL + "/api")
	if got := jar.Cookies(u); len(got) != 1 || got[0].Value != "node7" {
		t.Fatalf("challenge cookie missing from the jar: %v", got)
	}
	if len(out.Sensitive) != 1 || out.Sensitive[0] != "Authorization" {
		t.Fatalf("Sensitive = %v", out.Sensitive)
	}
	for k, v := range out.RequestHeaders {
		if strings.Contains(v, "s3cr3t") || strings.EqualFold(k, "Authorization") && !strings.HasPrefix(v, "NTLM ") {
			t.Fatalf("request header %s leaks credentials: %q", k, v)
		}
	}
	if out.Timing.Total < 0 || out.Timing.TimeToFirstByte < 0 {
		t.Fatalf("timing not captured: %+v", out.Timing)
	}
}

func TestNTLMUserPrincipalNameAndGet(t *testing.T) {
	srv := newNTLMServer(t, "NTLM", "pw", false)
	out := do(t, Input{Method: "GET", URL: srv.URL + "/api", Options: ntlmAuth("ada@corp.example", "pw")})
	if out.StatusCode != 200 || srv.user != "ada@corp.example" || srv.domain != "" {
		t.Fatalf("status %d, authenticated as %q in %q", out.StatusCode, srv.user, srv.domain)
	}
}

func TestNTLMWrongPasswordIsAPlain401(t *testing.T) {
	srv := newNTLMServer(t, "NTLM", "right", false)
	out := do(t, Input{Method: "POST", URL: srv.URL + "/api", Body: "x", Options: ntlmAuth(`CORP\ada`, "wrong")})
	if out.StatusCode != http.StatusUnauthorized || string(out.ExecuteOutput.Body) != "denied" {
		t.Fatalf("status %d body %q", out.StatusCode, out.ExecuteOutput.Body)
	}
	if got := srv.types(); len(got) != 2 || got[0] != 1 || got[1] != 3 {
		t.Fatalf("a refused login must not be retried, server saw message types %v", got)
	}
}

func TestNTLMOverTLSStaysOnHTTP1(t *testing.T) {
	srv := newNTLMServer(t, "NTLM", "pw", true) // the server offers HTTP/2
	out := do(t, Input{Method: "PUT", URL: srv.URL + "/api", Body: "payload", Options: ntlmAuth(`CORP\ada`, "pw")})
	if out.StatusCode != 200 || string(out.ExecuteOutput.Body) != "hello ada:payload" {
		t.Fatalf("status %d body %q", out.StatusCode, out.ExecuteOutput.Body)
	}
	for _, h := range srv.hits {
		if h.Proto != "HTTP/1.1" || h.Conn != srv.hits[0].Conn {
			t.Fatalf("NTLM needs one HTTP/1.1 connection, got %+v", srv.hits)
		}
	}
}

func TestNTLMInsideNegotiate(t *testing.T) {
	srv := newNTLMServer(t, "Negotiate", "pw", false)
	out := do(t, Input{Method: "GET", URL: srv.URL + "/api", Options: ntlmAuth(`CORP\ada`, "pw")})
	if out.StatusCode != 200 {
		t.Fatalf("status %d", out.StatusCode)
	}
	if got := srv.types(); len(got) != 3 || got[0] != 0 || got[1] != 1 || got[2] != 3 {
		t.Fatalf("server saw message types %v", got)
	}
	if srv.hits[1].Conn != srv.hits[2].Conn {
		t.Fatalf("legs used different connections: %+v", srv.hits)
	}
}

func TestNTLMEndpointThatNeedsNoAuthGetsTheBodyOnce(t *testing.T) {
	srv := newNTLMServer(t, "NTLM", "pw", false)
	out := do(t, Input{Method: "POST", URL: srv.URL + "/open", Body: "data", Options: ntlmAuth("ada", "pw")})
	if out.StatusCode != 200 || string(out.ExecuteOutput.Body) != "open:data" || len(srv.hits) != 1 {
		t.Fatalf("status %d body %q hits %+v", out.StatusCode, out.ExecuteOutput.Body, srv.hits)
	}
}

func TestNTLMFollowsRedirectsAndKeepsCredentialsOnTheirOrigin(t *testing.T) {
	srv := newNTLMServer(t, "NTLM", "pw", false)
	out := do(t, Input{Method: "GET", URL: srv.URL + "/hop", Options: ntlmAuth(`CORP\ada`, "pw")})
	if out.StatusCode != 200 || string(out.ExecuteOutput.Body) != "hello ada:" || len(out.Redirects) != 1 {
		t.Fatalf("status %d body %q redirects %v", out.StatusCode, out.ExecuteOutput.Body, out.Redirects)
	}

	var leaked []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = append(leaked, r.Header.Get("Authorization"))
		w.Header().Set("WWW-Authenticate", "NTLM")
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer other.Close()
	away := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusFound)
	}))
	defer away.Close()
	out = do(t, Input{Method: "GET", URL: away.URL, Options: ntlmAuth(`CORP\ada`, "pw")})
	if out.StatusCode != http.StatusUnauthorized || len(leaked) != 1 || leaked[0] != "" {
		t.Fatalf("another origin was sent NTLM messages: status %d, Authorization %q", out.StatusCode, leaked)
	}
}

func TestNTLMReportsADroppedConnection(t *testing.T) {
	srv := newNTLMServer(t, "NTLM", "pw", false)
	srv.closeAfterChallenge = true
	_, err := Do(context.Background(), Input{Method: "GET", URL: srv.URL + "/api", Options: ntlmAuth(`CORP\ada`, "pw")})
	if err == nil || !strings.Contains(err.Error(), "keep-alive") {
		t.Fatalf("expected a connection error, got %v", err)
	}
	if strings.Contains(err.Error(), "pw") && strings.Contains(err.Error(), "ada") {
		t.Fatalf("error names the credentials: %v", err)
	}
	if got := srv.types(); len(got) != 2 {
		t.Fatalf("no retry expected, server saw %v", got)
	}
}

func TestNTLMRejectsBadDirectivesAndOtherProtocols(t *testing.T) {
	srv := echo(t)
	for _, in := range []Input{
		{Method: "GET", URL: srv.URL, Options: Options{Auth: []string{"ntlm", "ada"}}},
		{Method: "GET", URL: srv.URL, Options: Options{Auth: []string{"ntlm", "ada", "pw", "extra"}}},
		{Method: "WEBSOCKET", URL: "ws" + strings.TrimPrefix(srv.URL, "http"), Options: ntlmAuth("ada", "pw")},
	} {
		_, err := Do(context.Background(), in)
		if err == nil || !strings.Contains(err.Error(), "ntlm") {
			t.Errorf("%s %v: expected an @auth ntlm error, got %v", in.Method, in.Options.Auth, err)
		}
	}
}
