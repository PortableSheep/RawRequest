// Package testapi is the small, predictable HTTP API that the end-to-end
// scenarios in e2e/suite talk to. Every endpoint exists to let a .http file
// prove one thing. The Go tests serve it in-process; the desktop UI tests run
// it as a program (e2e/cmd/testapi).
package testapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// Handler returns a fresh API with its own state.
func Handler() http.Handler {
	var mu sync.Mutex
	asks := map[string]int{}
	jobs := 0

	writeJSON := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	echo := func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		headers := map[string]string{}
		for k, v := range r.Header {
			headers[strings.ToLower(k)] = strings.Join(v, ", ")
		}
		query := map[string]string{}
		for k, v := range r.URL.Query() {
			query[k] = strings.Join(v, ",")
		}
		out := map[string]any{"method": r.Method, "path": r.URL.Path, "query": query, "headers": headers, "body": string(body)}
		var parsed any
		if json.Unmarshal(body, &parsed) == nil {
			out["json"] = parsed
		}
		writeJSON(w, 200, out)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/echo", echo)
	mux.HandleFunc("/total", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]int{"total": 3}) })
	mux.HandleFunc("/status/", func(w http.ResponseWriter, r *http.Request) {
		code, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/status/"))
		if err != nil {
			code = 400
		}
		writeJSON(w, code, map[string]int{"status": code})
	})
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ User, Password string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		if r.Method != http.MethodPost || in.User != "ada" || in.Password != "lovelace" {
			writeJSON(w, 401, map[string]string{"error": "bad credentials"})
			return
		}
		writeJSON(w, 200, map[string]string{"token": "tok-ada", "user": "ada"})
	})
	mux.HandleFunc("/me", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-ada" {
			writeJSON(w, 401, map[string]string{"error": "no token"})
			return
		}
		writeJSON(w, 200, map[string]string{"user": "ada"})
	})
	mux.HandleFunc("/basic", func(w http.ResponseWriter, r *http.Request) {
		if user, pass, ok := r.BasicAuth(); !ok || user != "ada" || pass != "lovelace" {
			w.Header().Set("WWW-Authenticate", `Basic realm="e2e"`)
			writeJSON(w, 401, map[string]string{"error": "basic auth required"})
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("/apikey", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "key-123" && r.URL.Query().Get("api_key") != "key-123" {
			writeJSON(w, 401, map[string]string{"error": "no key"})
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("/jobs", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		jobs++
		id := fmt.Sprintf("job-%d", jobs)
		mu.Unlock()
		writeJSON(w, 200, map[string]string{"id": id})
	})
	mux.HandleFunc("/jobs/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/jobs/")
		mu.Lock()
		asks[id]++
		n := asks[id]
		mu.Unlock()
		state := "pending"
		if n >= 3 && id != "never" {
			state = "done"
		}
		writeJSON(w, 200, map[string]any{"id": id, "state": state, "asks": n})
	})
	mux.HandleFunc("/cookie/set", func(w http.ResponseWriter, r *http.Request) {
		// Not Secure: the tests talk plain HTTP to 127.0.0.1.
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "abc123", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode})
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("/cookie/need", func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("session")
		if err != nil {
			writeJSON(w, 401, map[string]string{"error": "no cookie"})
			return
		}
		writeJSON(w, 200, map[string]string{"session": c.Value})
	})
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/echo", http.StatusFound) })
	mux.HandleFunc("/form", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		form := map[string]string{}
		for k, v := range r.PostForm {
			form[k] = strings.Join(v, ",")
		}
		writeJSON(w, 200, map[string]any{"form": form})
	})
	mux.HandleFunc("/upload", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		fields, files := map[string]string{}, map[string]string{}
		for k, v := range r.MultipartForm.Value {
			fields[k] = strings.Join(v, ",")
		}
		for k, v := range r.MultipartForm.File {
			f, _ := v[0].Open()
			data, _ := io.ReadAll(f)
			_ = f.Close()
			files[k] = string(data)
		}
		writeJSON(w, 200, map[string]any{"fields": fields, "files": files})
	})
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		writeJSON(w, 200, in)
	})
	mux.HandleFunc("/pets/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/broken") {
			writeJSON(w, 200, map[string]any{"id": "not a number", "name": "Rex"})
			return
		}
		writeJSON(w, 200, map[string]any{"id": 1, "name": "Rex"})
	})

	return mux
}
