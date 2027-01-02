package engine

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"

	"github.com/Azure/go-ntlmssp"

	hcl "rawrequest/internal/httpclientlogic"
)

// ntlmDrainLimit bounds how much of a challenge response body is read so the
// connection can be reused for the next leg.
const ntlmDrainLimit = 4 << 20

// useNTLM makes client answer NTLM challenges from the request's own origin.
// NTLM authenticates a connection, not a request, so the handshake runs inside
// one RoundTrip on a connection nothing else can take; redirects, the cookie
// jar, timing and the timeout keep working because they sit above it.
func (a authSpec) useNTLM(in *Input, client *http.Client) error {
	switch in.Method {
	case "WEBSOCKET", "WS", "GRPC":
		return errors.New("@auth ntlm only works with HTTP requests")
	}
	if client == nil {
		return errors.New("@auth ntlm needs an HTTP client")
	}
	base, ok := client.Transport.(*Transport)
	if !ok {
		return errors.New("@auth ntlm needs the engine transport")
	}
	target, err := url.Parse(in.URL)
	if err != nil {
		return err
	}
	if target.Host == "" {
		return errors.New("@auth ntlm needs an absolute URL")
	}
	client.Transport = &ntlmTransport{
		base:   base,
		origin: originOf(target),
		user:   a.args[0],
		pass:   a.args[1],
		jar:    client.Jar,
	}
	return nil
}

func originOf(u *url.URL) string {
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

type ntlmTransport struct {
	base       *Transport
	origin     string
	user, pass string
	jar        http.CookieJar

	mu              sync.Mutex
	verified, local *http.Transport
}

// conn returns the HTTP/1.1, single-connection transport for a hop. NTLM does
// not exist over HTTP/2, and a shared pool could hand the second leg a
// connection the server has not challenged.
func (t *ntlmTransport) conn(req *http.Request) *http.Transport {
	t.mu.Lock()
	defer t.mu.Unlock()
	slot, from := &t.verified, t.base.verified
	if hcl.IsLocalhostURL(req.URL.String()) { // the same choice Transport makes
		slot, from = &t.local, t.base.local
	}
	if *slot == nil {
		tr := from.Clone()
		tr.ForceAttemptHTTP2 = false
		tr.Protocols = new(http.Protocols)
		tr.Protocols.SetHTTP1(true)
		tr.TLSNextProto = nil
		if tr.TLSClientConfig != nil {
			tr.TLSClientConfig.NextProtos = []string{"http/1.1"}
		}
		tr.MaxConnsPerHost = 1
		*slot = tr
	}
	return *slot
}

func (t *ntlmTransport) CloseIdleConnections() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, tr := range []*http.Transport{t.verified, t.local} {
		if tr != nil {
			tr.CloseIdleConnections()
		}
	}
	t.base.CloseIdleConnections()
}

func (t *ntlmTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// A redirect to another origin gets neither the handshake nor the
	// credentials.
	if originOf(req.URL) != t.origin {
		return t.base.RoundTrip(req)
	}
	body, err := replayableBody(req)
	if err != nil {
		return nil, err
	}
	rt := t.conn(req)
	negotiate, err := ntlmssp.NewNegotiateMessage("", "")
	if err != nil {
		return nil, fmt.Errorf("NTLM: %w", err)
	}

	var cookies []*http.Cookie
	var challenged any // the connection the server challenged
	moved := false
	leg := func(scheme string, message []byte, last bool) (*http.Response, error) {
		out := req.Clone(req.Context())
		if out.Body, err = body(); err != nil {
			return nil, err
		}
		out.Header.Set("Authorization", scheme+" "+base64.StdEncoding.EncodeToString(message))
		mergeCookies(out, cookies)
		if !last {
			out.Close = false // closing would throw the challenge away
		}
		trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
			if challenged == nil {
				challenged = info.Conn
			} else if last && challenged != info.Conn {
				moved = true
			}
		}}
		res, err := rt.RoundTrip(out.WithContext(httptrace.WithClientTrace(out.Context(), trace)))
		if err != nil {
			rt.CloseIdleConnections()
		}
		return res, err
	}
	// finish hands a response to the caller and drops the dedicated
	// connection once its body has been read.
	finish := func(res *http.Response) *http.Response {
		res.Request = req
		res.Body = &closeAfter{ReadCloser: res.Body, after: rt.CloseIdleConnections}
		return res
	}

	// Leg 1 carries the negotiate message and the real body, so a server
	// that does not ask for NTLM still gets the whole request.
	scheme := "NTLM"
	res, err := leg(scheme, negotiate, false)
	if err != nil {
		return nil, err
	}
	challenge, offered := ntlmChallenge(res.Header, scheme)
	if res.StatusCode == http.StatusUnauthorized && challenge == nil && !offered {
		if _, negotiateOffered := ntlmChallenge(res.Header, "Negotiate"); negotiateOffered {
			// The server only speaks SPNEGO; it accepts raw NTLM inside it.
			cookies = t.keepCookies(req, res, cookies)
			drain(res)
			scheme, challenged = "Negotiate", nil
			if res, err = leg(scheme, negotiate, false); err != nil {
				return nil, err
			}
			challenge, _ = ntlmChallenge(res.Header, scheme)
		}
	}
	if res.StatusCode != http.StatusUnauthorized || challenge == nil {
		return finish(res), nil
	}

	authenticate, err := ntlmssp.NewAuthenticateMessage(challenge, t.user, t.pass, nil)
	if err != nil {
		res.Body.Close()
		rt.CloseIdleConnections()
		return nil, fmt.Errorf("NTLM: cannot answer the server's challenge: %w", err)
	}
	cookies = t.keepCookies(req, res, cookies)
	drain(res)

	// Leg 2 answers the challenge. Whatever comes back is the answer: a
	// second 401 means the credentials were refused and is not retried.
	res, err = leg(scheme, authenticate, true)
	if err != nil {
		return nil, err
	}
	if moved && res.StatusCode == http.StatusUnauthorized {
		res.Body.Close()
		rt.CloseIdleConnections()
		return nil, errNTLMConnection
	}
	return finish(res), nil
}

var errNTLMConnection = errors.New("NTLM: the server or a proxy closed the connection between the challenge and the answer, so the login could not be completed (NTLM needs a keep-alive connection)")

// replayableBody returns a factory for the request body, which every leg
// sends again.
func replayableBody(req *http.Request) (func() (io.ReadCloser, error), error) {
	if req.Body == nil || req.Body == http.NoBody {
		return func() (io.ReadCloser, error) { return http.NoBody, nil }, nil
	}
	if req.GetBody != nil {
		req.Body.Close()
		return req.GetBody, nil
	}
	data, err := io.ReadAll(req.Body)
	req.Body.Close()
	if err != nil {
		return nil, err
	}
	return func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }, nil
}

// ntlmChallenge finds scheme in WWW-Authenticate. It returns the decoded
// challenge when one is attached, and whether the scheme was offered at all.
func ntlmChallenge(h http.Header, scheme string) (message []byte, offered bool) {
	for _, value := range h.Values("WWW-Authenticate") {
		for _, part := range strings.Split(value, ",") {
			name, token, _ := strings.Cut(strings.TrimSpace(part), " ")
			if !strings.EqualFold(name, scheme) {
				continue
			}
			offered = true
			if data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(token)); err == nil && len(data) > 0 {
				return data, true
			}
		}
	}
	return nil, offered
}

// keepCookies saves cookies set by an intermediate response, which the
// http.Client above never sees, and returns them for the next leg.
func (t *ntlmTransport) keepCookies(req *http.Request, res *http.Response, have []*http.Cookie) []*http.Cookie {
	set := res.Cookies()
	if len(set) == 0 {
		return have
	}
	if t.jar != nil {
		t.jar.SetCookies(req.URL, set)
	}
	return append(have, set...)
}

// mergeCookies adds cookies to the request, replacing ones of the same name.
func mergeCookies(req *http.Request, add []*http.Cookie) {
	if len(add) == 0 {
		return
	}
	replaced := map[string]bool{}
	for _, c := range add {
		replaced[c.Name] = true
	}
	var pairs []string
	for _, c := range req.Cookies() {
		if !replaced[c.Name] {
			pairs = append(pairs, c.Name+"="+c.Value)
		}
	}
	latest := map[string]string{}
	var order []string
	for _, c := range add {
		if _, seen := latest[c.Name]; !seen {
			order = append(order, c.Name)
		}
		latest[c.Name] = c.Value
	}
	for _, name := range order {
		if latest[name] != "" && !expired(add, name) {
			pairs = append(pairs, name+"="+latest[name])
		}
	}
	if len(pairs) == 0 {
		req.Header.Del("Cookie")
		return
	}
	req.Header.Set("Cookie", strings.Join(pairs, "; "))
}

// expired reports whether the last cookie called name deletes it.
func expired(cookies []*http.Cookie, name string) bool {
	gone := false
	for _, c := range cookies {
		if c.Name == name {
			gone = c.MaxAge < 0
		}
	}
	return gone
}

// drain reads a response to its end so its connection returns to the pool.
func drain(res *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, ntlmDrainLimit))
	res.Body.Close()
}

type closeAfter struct {
	io.ReadCloser
	once  sync.Once
	after func()
}

func (c *closeAfter) Close() error {
	err := c.ReadCloser.Close()
	c.once.Do(c.after)
	return err
}
