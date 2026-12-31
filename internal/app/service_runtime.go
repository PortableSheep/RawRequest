package app

import (
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"rawrequest/internal/cli"
)

// ServiceConnection tells the frontend how to reach the local service.
type ServiceConnection struct {
	BaseURL string `json:"baseUrl"`
	Token   string `json:"token"`
}

// EnsureServiceRunning starts the local service when needed and blocks until
// it is healthy. The returned address can differ from the requested one when
// that port is taken.
func (a *App) EnsureServiceRunning(baseURL string) (ServiceConnection, error) {
	addr, err := serviceAddress(baseURL)
	if err != nil {
		return ServiceConnection{}, err
	}
	a.serviceMu.Lock()
	defer a.serviceMu.Unlock()

	running := cli.ServiceClient{BaseURL: a.service.BaseURL, Token: a.service.Token}
	if running.Token != "" && running.Healthy(750*time.Millisecond) {
		return a.service, nil
	}
	client, err := cli.StartService(addr)
	if err != nil {
		return ServiceConnection{}, err
	}
	pid := client.PID()
	a.managedService.Set(pid)
	go func() {
		client.Wait()
		a.managedService.ClearIfMatch(pid)
	}()
	a.service = ServiceConnection{BaseURL: client.BaseURL, Token: client.Token}
	return a.service, nil
}

// stopManagedService stops the currently owned service process, if any. It
// delegates ownership bookkeeping and best-effort process termination to
// a.managedService (internal/procowner), which App uses as its
// stopManagedSvcFn shutdown hook.
func (a *App) stopManagedService() error {
	return a.managedService.Stop()
}

// serviceAddress extracts host:port from a base URL. Only loopback addresses
// are accepted: the app never exposes its own service to the network.
func serviceAddress(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultServiceAddr, nil
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid service URL: %w", err)
	}
	if parsed.Host == "" {
		return "", fmt.Errorf("service URL missing host")
	}
	if !isLoopbackHost(parsed.Host) {
		return "", fmt.Errorf("service URL must be on this computer, got %s", parsed.Host)
	}
	port := parsed.Port()
	if port == "" {
		port = "7345"
	}
	return net.JoinHostPort(parsed.Hostname(), port), nil
}
