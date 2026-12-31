package cli

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

// ServiceTokenEnv hands the access token to a child service process. The
// environment keeps it out of the process list, unlike a flag.
const ServiceTokenEnv = "RAWREQUEST_SERVICE_TOKEN"

// NewServiceToken returns a random access token.
func NewServiceToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// ServiceClient talks to a local rawrequest service.
type ServiceClient struct {
	BaseURL string
	Token   string
	cmd     *exec.Cmd
}

// Do sends an authenticated request.
func (c *ServiceClient) Do(client *http.Client, req *http.Request) (*http.Response, error) {
	req.Header.Set("Authorization", "Bearer "+c.Token)
	return client.Do(req)
}

func (c *ServiceClient) post(path, payload string) error {
	req, err := http.NewRequest(http.MethodPost, c.BaseURL+path, strings.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(http.DefaultClient, req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(detail)))
	}
	return nil
}

// Healthy reports whether the service answers and accepts our token.
func (c *ServiceClient) Healthy(timeout time.Duration) bool {
	req, err := http.NewRequest(http.MethodGet, c.BaseURL+"/v1/health", nil)
	if err != nil {
		return false
	}
	resp, err := c.Do(&http.Client{Timeout: timeout}, req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// Stop ends a service started by StartService.
func (c *ServiceClient) Stop() {
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
		_ = c.cmd.Wait()
	}
}

// PID is the started process, or 0.
func (c *ServiceClient) PID() int {
	if c.cmd == nil || c.cmd.Process == nil {
		return 0
	}
	return c.cmd.Process.Pid
}

// Wait blocks until the started process exits.
func (c *ServiceClient) Wait() { _ = c.cmd.Wait() }

// StartService launches a private service process. It prefers addr but moves
// to a free port when something else, such as another window, is using it.
func StartService(addr string) (*ServiceClient, error) {
	token, err := NewServiceToken()
	if err != nil {
		return nil, err
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("invalid service address %q: %w", addr, err)
	}
	probe, err := net.Listen("tcp", addr)
	if err != nil {
		if probe, err = net.Listen("tcp", net.JoinHostPort(host, "0")); err != nil {
			return nil, fmt.Errorf("no port available for the local service: %w", err)
		}
	}
	addr = probe.Addr().String()
	probe.Close()

	exePath, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("cannot determine executable path: %w", err)
	}
	cmd := exec.Command(exePath, "service", "--addr", addr)
	cmd.Env = append(os.Environ(), ServiceTokenEnv+"="+token)
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("failed to start the local service: %w", err)
	}
	client := &ServiceClient{BaseURL: "http://" + addr, Token: token, cmd: cmd}
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if client.Healthy(500 * time.Millisecond) {
			return client, nil
		}
	}
	client.Stop()
	return nil, fmt.Errorf("the local service did not start at %s", addr)
}
