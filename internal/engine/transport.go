package engine

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"time"

	hcl "rawrequest/internal/httpclientlogic"
)

// Transport skips certificate checks for localhost only. Choosing per
// hop (not per request) means a redirect away from localhost is verified.
type Transport struct {
	verified *http.Transport
	local    *http.Transport
}

func (s *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if hcl.IsLocalhostURL(req.URL.String()) {
		return s.local.RoundTrip(req)
	}
	return s.verified.RoundTrip(req)
}

func (s *Transport) CloseIdleConnections() {
	s.verified.CloseIdleConnections()
	s.local.CloseIdleConnections()
}

// NewTransport applies the TLS and proxy settings in opts.
func NewTransport(opts Options) (*Transport, error) {
	base, err := tlsConfig(opts)
	if err != nil {
		return nil, err
	}
	proxy, err := proxyFunc(opts.Proxy)
	if err != nil {
		return nil, err
	}
	local := base.Clone()
	local.InsecureSkipVerify = true
	build := func(cfg *tls.Config) *http.Transport {
		return &http.Transport{TLSClientConfig: cfg, Proxy: proxy, ForceAttemptHTTP2: true, MaxIdleConnsPerHost: 256, IdleConnTimeout: 90 * time.Second}
	}
	return &Transport{verified: build(base), local: build(local)}, nil
}

func proxyFunc(raw string) (func(*http.Request) (*url.URL, error), error) {
	switch raw {
	case "":
		return http.ProxyFromEnvironment, nil
	case "none", "off":
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("invalid @proxy %q: expected a URL such as http://127.0.0.1:8888", raw)
	}
	return http.ProxyURL(u), nil
}

func tlsConfig(opts Options) (*tls.Config, error) {
	cfg := &tls.Config{InsecureSkipVerify: opts.Insecure}
	if opts.CA != "" {
		pem, err := os.ReadFile(opts.path(opts.CA))
		if err != nil {
			return nil, fmt.Errorf("cannot read @ca file: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("@ca file %s contains no PEM certificates", opts.CA)
		}
		cfg.RootCAs = pool
	}
	if opts.Cert != "" {
		key := opts.Key
		if key == "" {
			key = opts.Cert // a combined PEM holds both
		}
		cert, err := tls.LoadX509KeyPair(opts.path(opts.Cert), opts.path(key))
		if err != nil {
			return nil, fmt.Errorf("cannot load @cert: %w", err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	}
	return cfg, nil
}
