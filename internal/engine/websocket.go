package engine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	hcl "rawrequest/internal/httpclientlogic"

	"github.com/gorilla/websocket"
)

// wsIdle ends a non-interactive session once the server goes quiet.
const wsIdle = 2 * time.Second

var messageSeparator = regexp.MustCompile(`(?m)^===.*$`)

// splitMessages separates the messages of a WebSocket or client-streaming
// gRPC body, which are divided by lines starting with "===".
func splitMessages(body string) []string {
	var out []string
	for _, part := range messageSeparator.Split(strings.ReplaceAll(body, "\r\n", "\n"), -1) {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func doWebSocket(ctx context.Context, in Input) (Output, error) {
	out := Output{Method: "WEBSOCKET", URL: in.URL, Body: in.Body}
	target, err := url.Parse(in.URL)
	if err != nil {
		return out, createErr(err)
	}
	switch target.Scheme {
	case "http":
		target.Scheme = "ws"
	case "https":
		target.Scheme = "wss"
	case "ws", "wss":
	default:
		return out, createErr(fmt.Errorf("WebSocket URLs start with ws:// or wss://, got %q", in.URL))
	}
	if in.CheckURL != nil {
		if err := in.CheckURL(target); err != nil {
			return out, createErr(err)
		}
	}
	rt, err := newTransport(in)
	if err != nil {
		return out, createErr(err)
	}
	auth, err := parseAuth(in.Options.Auth)
	if err != nil {
		return out, createErr(err)
	}
	if auth.kind == "digest" || auth.kind == "aws" {
		return out, createErr(fmt.Errorf("@auth %s is not supported for WebSocket", auth.kind))
	}
	in.URL = target.String()
	if out.Sensitive, err = auth.prepare(ctx, &in, "", &http.Client{Transport: rt}); err != nil {
		return out, createErr(err)
	}
	normalizeAuthorization(in.Headers)
	out.URL = in.URL

	tr := rt.verified
	if hcl.IsLocalhostURL(strings.Replace(in.URL, "ws", "http", 1)) {
		tr = rt.local
	}
	dialer := websocket.Dialer{Proxy: tr.Proxy, TLSClientConfig: tr.TLSClientConfig, HandshakeTimeout: 30 * time.Second}
	if in.Jar != nil && !in.Options.NoCookies {
		dialer.Jar = in.Jar
	}
	header := http.Header{}
	for k, v := range in.Headers {
		if strings.EqualFold(k, "Sec-WebSocket-Protocol") {
			dialer.Subprotocols = strings.Split(strings.ReplaceAll(v, " ", ""), ",")
			continue
		}
		for _, one := range strings.Split(v, "\n") {
			header.Add(k, one)
		}
	}
	out.RequestHeaders = hcl.FlattenHeaders(header, false)

	// The timeout always covers connecting, but it must not cut off a live
	// session the user is typing into.
	dialCtx := ctx
	if in.Options.Timeout > 0 {
		var cancel context.CancelFunc
		dialCtx, cancel = context.WithTimeout(ctx, time.Duration(in.Options.Timeout)*time.Millisecond)
		defer cancel()
		if in.Outgoing == nil {
			ctx = dialCtx
		}
	}
	start := time.Now()
	conn, resp, err := dialer.DialContext(dialCtx, in.URL, header)
	if err != nil {
		if resp != nil {
			err = fmt.Errorf("%w (server answered %s)", err, resp.Status)
		}
		return out, &hcl.ExecuteError{Stage: hcl.StageDoRequest, Err: err}
	}
	defer conn.Close()
	conn.SetReadLimit(maxStreamBytes)
	out.StatusCode, out.StatusText = resp.StatusCode, resp.Status
	out.ResponseHeaders = hcl.FlattenHeaders(resp.Header, true)
	out.Timing.TimeToFirstByte = time.Since(start).Milliseconds()

	transcript := []StreamMessage{}
	record := func(kind, data string) {
		msg := StreamMessage{Kind: kind, Data: data, Time: time.Now().UTC().Format(time.RFC3339Nano)}
		transcript = append(transcript, msg)
		if in.OnStream != nil {
			msg.Interactive = kind == "open" && in.Outgoing != nil
			in.OnStream(msg)
		}
		out.Size += int64(len(data))
	}
	record("open", in.URL)

	incoming := make(chan string)
	closed := make(chan string, 1)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			kind, data, err := conn.ReadMessage()
			if err != nil {
				reason := "connection closed"
				if ce, ok := err.(*websocket.CloseError); ok {
					reason = strings.TrimSpace(fmt.Sprintf("closed by server (%d) %s", ce.Code, ce.Text))
				}
				closed <- reason
				return
			}
			text := string(data)
			if kind == websocket.BinaryMessage {
				text = "base64:" + base64.StdEncoding.EncodeToString(data)
			}
			select {
			case incoming <- text:
			case <-stop:
				return
			}
		}
	}()

	var writeErr error
	send := func(msg string) {
		if writeErr = conn.WriteMessage(websocket.TextMessage, []byte(msg)); writeErr == nil {
			record("out", msg)
		}
	}
	for _, msg := range splitMessages(in.Body) {
		send(msg)
	}

	outgoing := in.Outgoing
	idle := time.NewTimer(wsIdle)
	defer idle.Stop()
	reason := ""
	for reason == "" && writeErr == nil && out.Size < maxStreamBytes {
		var idleC <-chan time.Time
		if outgoing == nil {
			idleC = idle.C
		}
		select {
		case msg := <-incoming:
			record("in", msg)
			idle.Reset(wsIdle)
		case msg, ok := <-outgoing:
			if !ok {
				reason = "closed by client"
				break
			}
			send(msg)
		case reason = <-closed:
		case <-idleC:
			reason = "closed after going idle"
		case <-ctx.Done():
			reason = "closed by client"
		}
	}
	if writeErr != nil {
		reason = "send failed: " + writeErr.Error()
	}
	if reason == "" {
		reason = "closed: session size limit reached"
	}
	_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
	record("close", reason)

	out.Body = in.Body
	out.ExecuteOutput.Body, _ = json.Marshal(transcript)
	out.Timing.Total = time.Since(start).Milliseconds()
	return out, nil
}
