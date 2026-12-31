package engine

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	hcl "rawrequest/internal/httpclientlogic"
	tpl "rawrequest/internal/templating"
)

// StreamMessage is a live update from a WebSocket or streaming response.
type StreamMessage struct {
	Kind string `json:"kind"` // open | in | out | chunk | close
	Data string `json:"data"`
	Time string `json:"time"`
	// Interactive marks the "open" of a connection that accepts messages.
	Interactive bool `json:"interactive,omitempty"`
}

// Input describes one request after variable resolution.
type Input struct {
	Method    string
	URL       string
	Headers   map[string]string // repeated headers are joined with "\n"
	Body      string
	Options   Options
	UserAgent string

	Jar             http.CookieJar
	CloseConnection bool
	// Transport, when set, is reused across calls so load tests keep
	// connections alive. The caller closes it.
	Transport *Transport
	ReadBody  func(context.Context, *http.Response) ([]byte, error)

	// CheckURL, when set, can veto a destination. It runs for the initial
	// URL, every redirect hop and OAuth token endpoints.
	CheckURL func(*url.URL) error
	// OpenBrowser enables interactive OAuth logins. Nil disables them.
	OpenBrowser func(string) error

	OnStream func(StreamMessage)
	// Outgoing carries messages typed into a live WebSocket session. When
	// nil the session closes itself after going idle.
	Outgoing <-chan string
}

func (in Input) emit(kind, data string) {
	if in.OnStream != nil {
		in.OnStream(StreamMessage{Kind: kind, Data: data, Time: time.Now().UTC().Format(time.RFC3339Nano)})
	}
}

// Output is the response plus the request as it was actually sent.
type Output struct {
	hcl.ExecuteOutput
	Method string
	URL    string
	Body   string
	// Sensitive lists request headers added by @auth; display code masks them.
	Sensitive []string
	Redirects []Redirect
}

// Redirect is one hop that was followed.
type Redirect struct {
	Status int    `json:"status"`
	URL    string `json:"url"`
}

// Do executes a request over whichever protocol its method selects.
func Do(ctx context.Context, in Input) (Output, error) {
	in.Method = strings.ToUpper(strings.TrimSpace(in.Method))
	in.URL = tpl.ResolveDynamic(in.URL)
	in.Body = tpl.ResolveDynamic(in.Body)
	headers := make(map[string]string, len(in.Headers))
	for k, v := range in.Headers {
		headers[k] = tpl.ResolveDynamic(v)
	}
	in.Headers = headers

	switch in.Method {
	case "WEBSOCKET", "WS":
		return doWebSocket(ctx, in)
	case "GRPC":
		return doGRPC(ctx, in)
	}
	return doHTTP(ctx, in)
}

// checkHop limits redirects and applies CheckURL to each one.
func (in Input) checkHop(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if in.CheckURL != nil {
		return in.CheckURL(req.URL)
	}
	return nil
}

func createErr(err error) error {
	return &hcl.ExecuteError{Stage: hcl.StageCreateRequest, Err: err}
}

func doHTTP(ctx context.Context, in Input) (Output, error) {
	out := Output{Method: in.Method, URL: in.URL, Body: in.Body}

	if err := applyGraphQL(&in); err != nil {
		return out, createErr(err)
	}
	out.Method, out.Body = in.Method, in.Body

	wireBody, err := loadBody(in.Body, headerValue(in.Headers, "Content-Type"), in.Options)
	if err != nil {
		return out, createErr(err)
	}

	target, err := url.Parse(in.URL)
	if err != nil {
		return out, createErr(err)
	}
	if in.CheckURL != nil {
		if err := in.CheckURL(target); err != nil {
			return out, createErr(err)
		}
	}

	rt := in.Transport
	if rt == nil {
		if rt, err = newTransport(in); err != nil {
			return out, createErr(err)
		}
		defer rt.CloseIdleConnections()
	}

	client := &http.Client{Transport: rt}
	if in.Jar != nil && !in.Options.NoCookies {
		client.Jar = in.Jar
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if in.Options.NoRedirect {
			return http.ErrUseLastResponse
		}
		if err := in.checkHop(req, via); err != nil {
			return err
		}
		// net/http drops Authorization across hosts; do the same for API keys.
		if req.URL.Host != via[0].URL.Host {
			for _, name := range out.Sensitive {
				req.Header.Del(name)
			}
		}
		hop := Redirect{URL: via[len(via)-1].URL.String()}
		if req.Response != nil {
			hop.Status = req.Response.StatusCode
		}
		out.Redirects = append(out.Redirects, hop)
		return nil
	}

	auth, err := parseAuth(in.Options.Auth)
	if err != nil {
		return out, createErr(err)
	}
	applied, err := auth.prepare(ctx, &in, wireBody, client)
	if err != nil {
		return out, createErr(err)
	}
	normalizeAuthorization(in.Headers)
	if target, err = url.Parse(in.URL); err != nil { // auth may have added a query
		return out, createErr(err)
	}
	out.URL = in.URL
	out.Sensitive = applied

	// The timeout covers the request itself, not an interactive login above.
	sendCtx := ctx
	if in.Options.Timeout > 0 {
		var cancel context.CancelFunc
		sendCtx, cancel = context.WithTimeout(ctx, time.Duration(in.Options.Timeout)*time.Millisecond)
		defer cancel()
	}
	send := func() (hcl.ExecuteOutput, error) {
		out.Redirects = nil
		return hcl.Execute(hcl.ExecuteInput{
			Context:               sendCtx,
			Method:                in.Method,
			URL:                   in.URL,
			Headers:               in.Headers,
			Body:                  strings.NewReader(wireBody),
			RawBody:               wireBody,
			DefaultUserAgent:      in.UserAgent,
			SetDefaultContentType: true,
			CloseConnection:       in.CloseConnection,
			Client:                client,
			ReadBody:              readStreaming(in),
		})
	}
	res, err := send()
	if err != nil {
		return out, err
	}
	if auth.kind == "digest" && res.StatusCode == http.StatusUnauthorized {
		header, ok := digestAuthorization(res.ResponseHeaders["www-authenticate"], auth, in.Method, target)
		if ok {
			in.Headers["Authorization"] = header
			out.Sensitive = append(out.Sensitive, "Authorization")
			if res, err = send(); err != nil {
				return out, err
			}
		}
	}
	out.ExecuteOutput = res
	return out, nil
}

func headerValue(headers map[string]string, name string) string {
	for k, v := range headers {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

func setHeader(headers map[string]string, name, value string) {
	for k := range headers {
		if strings.EqualFold(k, name) {
			delete(headers, k)
		}
	}
	headers[name] = value
}
