package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestRunExecutesChainWithScriptsAndSession(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "1"})
			_, _ = io.WriteString(w, `{"token":"T"}`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"auth": r.Header.Get("Authorization"), "cookie": r.Header.Get("Cookie"), "saved": r.URL.Query().Get("s")})
	}))
	defer api.Close()
	_, server := newTestServiceServer(t, newAppWithTestVault(t))
	payload := map[string]any{
		"id": "r1", "fileId": "f", "environment": "dev", "index": 1,
		"variables":    map[string]string{"base": "http://wrong.invalid"},
		"environments": map[string]any{"dev": map[string]string{"base": api.URL}},
		"requests": []map[string]any{
			{"name": "login", "method": "POST", "url": "{{base}}/login", "headers": map[string]string{}, "postScript": "setVar('s', response.json.token)"},
			{"name": "me", "method": "GET", "url": "{{base}}/me?s={{s}}", "headers": map[string]string{"Authorization": "Bearer {{login.response.body.token}}"}, "depends": "login"},
		},
	}
	resp := postJSONTo(t, server.URL, "/v1/run", payload)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, readBody(t, resp))
	}
	got := mustDecodeJSON[runResult](t, resp)
	if len(got.Steps) != 2 || got.Steps[0].Index != 0 || got.Session["s"] != "T" {
		t.Fatalf("result %+v", got)
	}
	last := got.Steps[1]
	if want := `{"auth":"Bearer T","cookie":"sid=1","saved":"T"}`; strings.TrimSpace(last.Body) != want {
		t.Errorf("sent %s, want %s", last.Body, want)
	}
	if auth := last.Request.Headers["Authorization"]; strings.Contains(auth, "T") {
		t.Errorf("preview shows the credential: %q", auth)
	}

	scope := map[string]any{"fileId": "f"}
	if body := readBody(t, postJSONTo(t, server.URL, "/v1/list-cookies", scope)); !strings.Contains(body, `"sid"`) {
		t.Errorf("cookies = %s", body)
	}
	postJSONTo(t, server.URL, "/v1/clear-session", scope)
	if body := readBody(t, postJSONTo(t, server.URL, "/v1/list-cookies", scope)); strings.Contains(body, `"sid"`) {
		t.Errorf("cookies survived clearing: %s", body)
	}
}

func TestRunCancelAndTimeout(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer slow.Close()
	app := newAppWithTestVault(t)
	_, server := newTestServiceServer(t, app)
	run := func(options map[string]any) runStep {
		return mustDecodeJSON[runResult](t, postJSONTo(t, server.URL, "/v1/run", map[string]any{
			"id": "slow", "requests": []map[string]any{{"method": "GET", "url": slow.URL, "options": options}},
		})).Steps[0]
	}
	if got := run(map[string]any{"timeout": 50}); !strings.Contains(got.Error, "timeout after 50ms") {
		t.Errorf("timeout: %+v", got)
	}
	time.AfterFunc(100*time.Millisecond, func() { app.cancelRequest("slow") })
	if got := run(nil); !got.Cancelled {
		t.Errorf("cancel: %+v", got)
	}
}

func TestRunLiveWebSocket(t *testing.T) {
	ws := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		if _, msg, err := conn.ReadMessage(); err == nil {
			_ = conn.WriteMessage(websocket.TextMessage, append([]byte("re:"), msg...))
		}
	}))
	defer ws.Close()
	app := newAppWithTestVault(t)
	_, server := newTestServiceServer(t, app)
	go func() {
		for i := 0; i < 100 && app.sendToSession("live", "hi") != nil; i++ {
			time.Sleep(10 * time.Millisecond)
		}
	}()
	got := mustDecodeJSON[runResult](t, postJSONTo(t, server.URL, "/v1/run", map[string]any{
		"id": "live", "live": true, "requests": []map[string]any{{"method": "WEBSOCKET", "url": ws.URL}},
	}))
	if !strings.Contains(got.Steps[0].Body, "re:hi") {
		t.Fatalf("transcript %s", got.Steps[0].Body)
	}
	if resp := postJSONTo(t, server.URL, "/v1/session-send", map[string]any{"id": "live", "message": "x"}); resp.StatusCode != http.StatusConflict {
		t.Errorf("sending to a closed session: %d", resp.StatusCode)
	}
}

func TestLoadTestRuns(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer api.Close()
	app := newAppWithTestVault(t)
	events, stop := app.subscribeEvents(1024)
	defer stop()
	_, server := newTestServiceServer(t, app)
	resp := postJSONTo(t, server.URL, "/v1/start-load-test", map[string]any{
		"id": "lt", "variables": map[string]string{"u": api.URL}, "requests": []map[string]any{{"method": "GET", "url": "{{u}}"}},
		"loadConfigJson": `{"iterations":20,"concurrent":4}`,
	})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status %d: %s", resp.StatusCode, readBody(t, resp))
	}
	timeout := time.After(10 * time.Second)
	for {
		select {
		case evt := <-events:
			if evt.Event != loadTestDoneEventName {
				continue
			}
			data, _ := json.Marshal(evt.Payload)
			if !strings.Contains(string(data), `"successfulRequests":20`) {
				t.Fatalf("results %s", data)
			}
			return
		case <-timeout:
			t.Fatal("load test did not finish")
		}
	}
}

func TestStartLoadTestRejectsBadInput(t *testing.T) {
	_, server := newTestServiceServer(t, newAppWithTestVault(t))
	for name, payload := range map[string]map[string]any{
		"no request": {"id": "a", "loadConfigJson": "{}"},
		"unresolved": {"id": "a", "loadConfigJson": "{}", "requests": []map[string]any{{"method": "GET", "url": "{{nope}}"}}},
		"no id":      {"loadConfigJson": "{}", "requests": []map[string]any{{"method": "GET", "url": "http://x"}}},
	} {
		if resp := postJSONTo(t, server.URL, "/v1/start-load-test", payload); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d", name, resp.StatusCode)
		}
	}
}

func TestCancelUnknownRequestIsHarmless(t *testing.T) {
	_, server := newTestServiceServer(t, nil)
	if resp := postJSONTo(t, server.URL, "/v1/cancel-request", map[string]any{"requestId": "nope"}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestPostRoutesRejectOtherInput(t *testing.T) {
	_, server := newTestServiceServer(t, nil)
	for _, path := range []string{"/v1/run", "/v1/cancel-request", "/v1/list-cookies"} {
		if resp := requestTo(t, http.MethodGet, server.URL, path, ""); resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("GET %s: %d", path, resp.StatusCode)
		}
		for _, body := range []string{"not-json", `{"unexpectedField":true}`} {
			if resp := postRawTo(t, server.URL, path, []byte(body)); resp.StatusCode != http.StatusBadRequest {
				t.Errorf("%s with %s: %d", path, body, resp.StatusCode)
			}
		}
	}
}

func TestServiceAccessControl(t *testing.T) {
	_, server := newTestServiceServer(t, nil)
	for name, tc := range map[string]struct {
		method, token, origin, host, query string
		want                               int
	}{
		"app on macOS":        {"GET", testServiceToken, "wails://wails", "", "", 200},
		"app on Windows":      {"GET", testServiceToken, "http://wails.localhost", "", "", 200},
		"dev server":          {"GET", testServiceToken, "http://localhost:4200", "", "", 200},
		"cli":                 {"GET", testServiceToken, "", "", "", 200},
		"preflight":           {"OPTIONS", "", "wails://wails", "", "", 204},
		"no token":            {"GET", "", "", "", "", 401},
		"wrong token":         {"GET", "x", "", "", "", 401},
		"token in query":      {"GET", "", "", "", "?token=" + testServiceToken, 401},
		"website":             {"GET", testServiceToken, "https://evil.example", "", "", 403},
		"website preflight":   {"OPTIONS", "", "https://evil.example", "", "", 403},
		"lookalike origin":    {"GET", testServiceToken, "http://localhost.evil.example", "", "", 403},
		"rebound DNS name":    {"GET", testServiceToken, "", "evil.example", "", 403},
		"localhost as a Host": {"GET", testServiceToken, "", "localhost:7345", "", 200},
	} {
		req, _ := http.NewRequest(tc.method, server.URL+"/v1/health"+tc.query, nil)
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		if tc.host != "" {
			req.Host = tc.host
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Errorf("%s: %d, want %d", name, resp.StatusCode, tc.want)
		}
		if allowed := resp.Header.Get("Access-Control-Allow-Origin"); tc.want == 403 && allowed != "" {
			t.Errorf("%s: CORS header %q", name, allowed)
		}
	}
}

func TestServiceAddressStaysLocal(t *testing.T) {
	for raw, want := range map[string]string{"": defaultServiceAddr, "http://localhost": "localhost:7345", "http://[::1]:9": "[::1]:9"} {
		if got, err := serviceAddress(raw); err != nil || got != want {
			t.Errorf("%q: %q, %v", raw, got, err)
		}
	}
	if _, err := serviceAddress("http://0.0.0.0:7345"); err == nil {
		t.Error("a network address should be refused")
	}
}

func TestResponseFilesArePrivateAndUnique(t *testing.T) {
	app := NewApp()
	dir := t.TempDir()
	file := dir + "/my api.http"
	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		path, err := app.SaveResponseFile(file, `{"status":200}`)
		if err != nil || seen[path] {
			t.Fatalf("path %q, err %v", path, err)
		}
		seen[path] = true
		if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
			t.Errorf("mode %v", info.Mode())
		}
	}
	if data, _ := os.ReadFile(dir + "/my api.responses/.gitignore"); string(data) != "*\n" {
		t.Errorf("gitignore = %q", data)
	}
	var items []HistoryItem
	if err := json.Unmarshal([]byte(app.LoadFileHistoryFromDir("my api", dir)), &items); err != nil || len(items) != 3 {
		t.Fatalf("loaded %d items, %v", len(items), err)
	}
	at, err := time.Parse(time.RFC3339, items[0].Timestamp)
	if err != nil || time.Since(at) > time.Minute || time.Since(at) < -time.Minute {
		t.Errorf("timestamp %q", items[0].Timestamp)
	}
}
