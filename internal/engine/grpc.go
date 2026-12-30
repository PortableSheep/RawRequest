package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	hcl "rawrequest/internal/httpclientlogic"

	"github.com/fullstorydev/grpcurl"
	"github.com/golang/protobuf/proto" //nolint:staticcheck // grpcurl's handler interface uses the v1 API
	"github.com/jhump/protoreflect/desc"
	"github.com/jhump/protoreflect/desc/protoparse"
	"github.com/jhump/protoreflect/grpcreflect"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// grpcTarget splits "[grpc[s]://]host:port/package.Service/Method".
func grpcTarget(raw string) (host, method string, useTLS bool, err error) {
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok {
		scheme, rest = "", raw
	}
	host, method, ok = strings.Cut(rest, "/")
	if !ok || host == "" || strings.Count(method, "/") != 1 {
		return "", "", false, fmt.Errorf("gRPC URLs look like localhost:50051/package.Service/Method, got %q", raw)
	}
	switch scheme {
	case "grpcs", "https":
		useTLS = true
	case "grpc", "http":
	case "":
		useTLS = !hcl.IsLocalhostURL("http://" + host)
	default:
		return "", "", false, fmt.Errorf("unsupported gRPC scheme %q (use grpc:// or grpcs://)", scheme)
	}
	if _, _, splitErr := net.SplitHostPort(host); splitErr != nil {
		if useTLS {
			host = net.JoinHostPort(host, "443")
		} else {
			host = net.JoinHostPort(host, "80")
		}
	}
	return host, method, useTLS, nil
}

type grpcCapture struct {
	in        Input
	formatter grpcurl.Formatter
	messages  []string
	headers   metadata.MD
	trailers  metadata.MD
	status    *status.Status // nil means OK
	err       error
	size      int
}

func (g *grpcCapture) OnResolveMethod(*desc.MethodDescriptor) {}
func (g *grpcCapture) OnSendHeaders(metadata.MD)              {}
func (g *grpcCapture) OnReceiveHeaders(md metadata.MD)        { g.headers = md }
func (g *grpcCapture) OnReceiveResponse(m proto.Message) {
	text, err := g.formatter(m)
	if err != nil {
		g.err = err
		return
	}
	if g.size += len(text); g.size > maxStreamBytes {
		g.err = errors.New("stream exceeded the size limit")
		return
	}
	g.messages = append(g.messages, text)
	g.in.emit("in", text)
}
func (g *grpcCapture) OnReceiveTrailers(st *status.Status, md metadata.MD) {
	g.status, g.trailers = st, md
}

func doGRPC(ctx context.Context, in Input) (Output, error) {
	out := Output{Method: "GRPC", URL: in.URL, Body: in.Body}
	host, method, useTLS, err := grpcTarget(in.URL)
	if err != nil {
		return out, createErr(err)
	}
	if in.CheckURL != nil {
		if err := in.CheckURL(&url.URL{Scheme: "grpc", Host: host, Path: "/" + method}); err != nil {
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
	if auth.kind == "digest" || auth.kind == "aws" || (len(auth.args) == 3 && auth.args[2] == "query") {
		return out, createErr(fmt.Errorf("this @auth %s form is not supported for gRPC", auth.kind))
	}
	if out.Sensitive, err = auth.prepare(ctx, &in, "", &http.Client{Transport: rt}); err != nil {
		return out, createErr(err)
	}
	normalizeAuthorization(in.Headers)
	out.RequestHeaders = in.Headers

	if in.Options.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(in.Options.Timeout)*time.Millisecond)
		defer cancel()
	}
	var creds credentials.TransportCredentials
	if useTLS {
		cfg := rt.verified.TLSClientConfig
		if hcl.IsLocalhostURL("https://" + host) {
			cfg = rt.local.TLSClientConfig
		}
		creds = credentials.NewTLS(cfg.Clone())
	}
	start := time.Now()
	dialCtx, cancelDial := context.WithTimeout(ctx, 15*time.Second)
	defer cancelDial()
	conn, err := grpcurl.BlockingDial(dialCtx, "tcp", host, creds)
	if err != nil {
		return out, &hcl.ExecuteError{Stage: hcl.StageDoRequest, Err: fmt.Errorf("cannot connect to %s: %w", host, err)}
	}
	defer conn.Close()
	out.Timing.TCPConnect = time.Since(start).Milliseconds()

	var headers []string
	for k, v := range in.Headers {
		if strings.EqualFold(k, "Content-Type") || strings.EqualFold(k, "User-Agent") {
			continue
		}
		for _, one := range strings.Split(v, "\n") {
			headers = append(headers, k+": "+one)
		}
	}

	var source grpcurl.DescriptorSource
	if in.Options.Proto != "" {
		source, err = protoSource(in.Options)
		if err != nil {
			return out, createErr(fmt.Errorf("cannot load @proto: %w", err))
		}
	} else {
		reflectCtx := metadata.NewOutgoingContext(ctx, grpcurl.MetadataFromHeaders(headers))
		client := grpcreflect.NewClientAuto(reflectCtx, conn)
		defer client.Reset()
		source = grpcurl.DescriptorSourceFromServer(ctx, client)
	}

	messages := splitMessages(in.Body)
	parser, formatter, err := grpcurl.RequestParserAndFormatter(grpcurl.FormatJSON, source, strings.NewReader(strings.Join(messages, "\n")), grpcurl.FormatOptions{EmitJSONDefaultFields: true})
	if err != nil {
		return out, createErr(err)
	}
	for _, m := range messages {
		in.emit("out", m)
	}
	capture := &grpcCapture{in: in, formatter: formatter}
	if err := grpcurl.InvokeRPC(ctx, source, conn, method, headers, capture, parser.Next); err != nil {
		if errors.Is(err, grpcurl.ErrReflectionNotSupported) {
			err = errors.New("the server does not support reflection; add @proto ./service.proto to the request")
		}
		return out, &hcl.ExecuteError{Stage: hcl.StageDoRequest, Err: err}
	}
	if capture.err != nil {
		return out, &hcl.ExecuteError{Stage: hcl.StageReadBody, Err: capture.err}
	}

	st := capture.status
	out.StatusCode = grpcHTTPStatus(st.Code())
	out.StatusText = strconv.Itoa(out.StatusCode) + " " + st.Code().String()
	out.ResponseHeaders = map[string]string{"content-type": "application/json"}
	for _, md := range []metadata.MD{capture.headers, capture.trailers} {
		for k, values := range md {
			if k != "content-type" {
				out.ResponseHeaders[k] = strings.Join(values, ", ")
			}
		}
	}
	out.ResponseHeaders["grpc-status"] = strconv.Itoa(int(st.Code()))
	if st.Message() != "" {
		out.ResponseHeaders["grpc-message"] = st.Message()
	}

	var body bytes.Buffer
	switch {
	case len(capture.messages) == 1:
		body.WriteString(capture.messages[0])
	case len(capture.messages) > 1:
		body.WriteString("[\n" + strings.Join(capture.messages, ",\n") + "\n]")
	case st.Code() != codes.OK:
		fmt.Fprintf(&body, `{"code": %q, "message": %q}`, st.Code().String(), st.Message())
	}
	out.ExecuteOutput.Body = body.Bytes()
	out.Size = int64(body.Len())
	out.Timing.Total = time.Since(start).Milliseconds()
	return out, nil
}

// protoSource reads the @proto file and its imports through opts.read.
func protoSource(opts Options) (grpcurl.DescriptorSource, error) {
	path := opts.path(opts.Proto)
	parser := protoparse.Parser{
		ImportPaths:           []string{filepath.Dir(path)},
		IncludeSourceCodeInfo: true,
		Accessor: func(name string) (io.ReadCloser, error) {
			data, err := opts.read(name)
			if err != nil {
				return nil, err
			}
			return io.NopCloser(bytes.NewReader(data)), nil
		},
	}
	files, err := parser.ParseFiles(filepath.Base(path))
	if err != nil {
		return nil, err
	}
	return grpcurl.DescriptorSourceFromFileDescriptors(files...)
}

// grpcHTTPStatus uses the standard gRPC-to-HTTP mapping so status checks,
// colours and exit codes work the same for every protocol.
func grpcHTTPStatus(c codes.Code) int {
	switch c {
	case codes.OK:
		return 200
	case codes.InvalidArgument, codes.FailedPrecondition, codes.OutOfRange:
		return 400
	case codes.Unauthenticated:
		return 401
	case codes.PermissionDenied:
		return 403
	case codes.NotFound:
		return 404
	case codes.AlreadyExists, codes.Aborted:
		return 409
	case codes.ResourceExhausted:
		return 429
	case codes.Canceled:
		return 499
	case codes.Unimplemented:
		return 501
	case codes.Unavailable:
		return 503
	case codes.DeadlineExceeded:
		return 504
	}
	return 500
}
