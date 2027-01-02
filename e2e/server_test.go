package e2e

import (
	"net/http/httptest"
	"testing"

	"rawrequest/e2e/testapi"
)

// newAPI serves the test API for one test.
func newAPI(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(testapi.Handler())
	t.Cleanup(server.Close)
	return server
}
