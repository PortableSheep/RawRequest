package app

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"rawrequest/internal/cli"
	hcl "rawrequest/internal/httpclientlogic"
)

const defaultServiceAddr = "127.0.0.1:7345"

func StartServiceServer(opts *cli.Options) error {
	addr := defaultServiceAddr
	if opts != nil {
		if trimmed := strings.TrimSpace(opts.ServiceAddr); trimmed != "" {
			addr = trimmed
		}
	}

	token := os.Getenv(cli.ServiceTokenEnv)
	managed := token != "" // started by the app or `rawrequest load`
	_ = os.Unsetenv(cli.ServiceTokenEnv)
	if !managed {
		var err error
		if token, err = cli.NewServiceToken(); err != nil {
			return err
		}
	}

	svc := &httpService{app: NewApp(), token: token}
	server := &http.Server{
		Addr:              addr,
		Handler:           svc.handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}

	if managed {
		go exitWithParent()
		fmt.Fprintf(os.Stderr, "RawRequest service listening on http://%s\n", listener.Addr())
	} else {
		fmt.Fprintf(os.Stderr, "RawRequest service listening on http://%s\nSend this header with every request:\n  Authorization: Bearer %s\n", listener.Addr(), token)
	}
	return server.Serve(listener)
}

// exitWithParent stops a managed service once the process that started it is
// gone. The original parent may legitimately be PID 1, as in a container.
func exitWithParent() {
	parent := os.Getppid()
	for range time.Tick(time.Second) {
		if os.Getppid() != parent {
			os.Exit(0)
		}
	}
}

type httpService struct {
	app   *App
	token string
}

// handler is the full stack: access control in front of the routes.
func (s *httpService) handler() http.Handler {
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	return withAccessControl(s.token, mux)
}

// registerRoutes wires every transport route to its handler. GET-only
// endpoints (health, the SSE stream) register directly since each has its
// own method handling; every other route is POST-only and is registered via
// post(), which centralizes the "reject non-POST with 405" behavior instead
// of repeating a method check inside each handler.
func (s *httpService) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/v1/health", s.handleHealth)
	mux.HandleFunc("/v1/events", s.handleEvents)

	post := func(pattern string, handler http.HandlerFunc) {
		mux.HandleFunc(pattern, requirePostMethod(handler))
	}

	post("/v1/run", s.handleRun)
	post("/v1/session-send", s.handleSessionSend)
	post("/v1/list-cookies", s.handleListCookies)
	post("/v1/clear-session", s.handleClearSession)
	post("/v1/cancel-request", s.handleCancelRequest)
	post("/v1/start-load-test", s.handleStartLoadTest)
	post("/v1/get-script-logs", s.handleGetScriptLogs)
	post("/v1/clear-script-logs", s.handleClearScriptLogs)
	post("/v1/record-script-log", s.handleRecordScriptLog)
	post("/v1/load-file-history-from-dir", s.handleLoadFileHistoryFromDir)
	post("/v1/load-file-history-from-run-location", s.handleLoadFileHistoryFromRunLocation)
	post("/v1/clear-file-history", s.handleClearFileHistory)
	post("/v1/save-response-file", s.handleSaveResponseFile)
	post("/v1/save-response-file-to-run-location", s.handleSaveResponseFileToRunLocation)

	// Secret management
	post("/v1/list-secrets", s.handleListSecrets)
	post("/v1/save-secret", s.handleSaveSecret)
	post("/v1/delete-secret", s.handleDeleteSecret)
	post("/v1/get-secret-value", s.handleGetSecretValue)
	post("/v1/get-vault-info", s.handleGetVaultInfo)
	post("/v1/has-master-password", s.handleHasMasterPassword)
	post("/v1/set-master-password", s.handleSetMasterPassword)
	post("/v1/verify-master-password", s.handleVerifyMasterPassword)
	post("/v1/reset-vault", s.handleResetVault)
	post("/v1/export-secrets", s.handleExportSecrets)

	// Import
	post("/v1/import-collection", s.handleImportCollection)

	// Binary response save
	post("/v1/save-binary-response", s.handleSaveBinaryResponse)
}

// requirePostMethod wraps a handler so that any non-POST request is rejected
// with 405 before the handler body runs, centralizing the method check that
// used to be duplicated at the top of every POST-only handler.
func requirePostMethod(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		next(w, r)
	}
}

func (s *httpService) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeServiceJSON(w, serviceHealth{Status: "ok", Version: Version})
}

func (s *httpService) handleEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	ch, unsubscribe := s.app.subscribeEvents(256)
	defer unsubscribe()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher.Flush()

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case evt, ok := <-ch:
			if !ok {
				return
			}
			data, err := json.Marshal(evt)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
				return
			}
			flusher.Flush()
		case <-heartbeat.C:
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// decodeJSONBody decodes the request body as JSON into a new T, rejecting
// unknown fields (see decodeServicePayload). On failure it writes a 400 and
// returns ok=false so callers can simply `return` without duplicating the
// error response boilerplate that used to appear in every handler.
func decodeJSONBody[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	var payload T
	if err := decodeServicePayload(r, &payload); err != nil {
		writeServiceError(w, http.StatusBadRequest, err)
		return payload, false
	}
	return payload, true
}

// writeJSONOrError writes result as JSON on success, or maps a non-nil err
// to errStatus and writes it as the response body. This is the shared
// "call -> map error -> encode" tail for handlers whose app call returns
// (result, error).
func writeJSONOrError[T any](w http.ResponseWriter, result T, err error, errStatus int) {
	if err != nil {
		writeServiceError(w, errStatus, err)
		return
	}
	writeServiceJSON(w, result)
}

// writeTextOrError is writeJSONOrError's plain-text counterpart, used by
// handlers that return a bare string result (e.g. secret values).
func writeTextOrError(w http.ResponseWriter, result string, err error, errStatus int) {
	if err != nil {
		writeServiceError(w, errStatus, err)
		return
	}
	writeServiceText(w, result)
}

// writeNoContentOrError writes 204 on success (err == nil), or maps a
// non-nil err to errStatus. Used by handlers whose app call only returns an
// error (no result payload).
func writeNoContentOrError(w http.ResponseWriter, err error, errStatus int) {
	if err != nil {
		writeServiceError(w, errStatus, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func decodeServicePayload(r *http.Request, dst any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return fmt.Errorf("invalid json payload: %w", err)
	}
	return nil
}

func writeServiceText(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(body))
}

func writeServiceJSON(w http.ResponseWriter, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(payload)
}

func writeServiceError(w http.ResponseWriter, status int, err error) {
	http.Error(w, err.Error(), status)
}

func decodeBase64Body(encoded string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(encoded)
}

type cancelRequestPayload struct {
	RequestID string `json:"requestId"`
}

func (s *httpService) handleCancelRequest(w http.ResponseWriter, r *http.Request) {
	payload, ok := decodeJSONBody[cancelRequestPayload](w, r)
	if !ok {
		return
	}
	s.app.cancelRequest(payload.RequestID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *httpService) handleGetScriptLogs(w http.ResponseWriter, r *http.Request) {
	if _, ok := decodeJSONBody[struct{}](w, r); !ok {
		return
	}
	writeServiceJSON(w, s.app.GetScriptLogs())
}

func (s *httpService) handleClearScriptLogs(w http.ResponseWriter, r *http.Request) {
	if _, ok := decodeJSONBody[struct{}](w, r); !ok {
		return
	}
	s.app.ClearScriptLogs()
	w.WriteHeader(http.StatusNoContent)
}

type recordScriptLogPayload struct {
	Level   string `json:"level"`
	Source  string `json:"source"`
	Message string `json:"message"`
}

func (s *httpService) handleRecordScriptLog(w http.ResponseWriter, r *http.Request) {
	payload, ok := decodeJSONBody[recordScriptLogPayload](w, r)
	if !ok {
		return
	}
	s.app.RecordScriptLog(payload.Level, payload.Source, payload.Message)
	w.WriteHeader(http.StatusNoContent)
}

type loadFileHistoryFromDirPayload struct {
	FileID string `json:"fileId"`
	Dir    string `json:"dir"`
}

func (s *httpService) handleLoadFileHistoryFromDir(w http.ResponseWriter, r *http.Request) {
	payload, ok := decodeJSONBody[loadFileHistoryFromDirPayload](w, r)
	if !ok {
		return
	}
	writeServiceText(w, s.app.LoadFileHistoryFromDir(payload.FileID, payload.Dir))
}

type loadFileHistoryFromRunLocationPayload struct {
	FileID string `json:"fileId"`
}

func (s *httpService) handleLoadFileHistoryFromRunLocation(w http.ResponseWriter, r *http.Request) {
	payload, ok := decodeJSONBody[loadFileHistoryFromRunLocationPayload](w, r)
	if !ok {
		return
	}
	writeServiceText(w, s.app.LoadFileHistoryFromRunLocation(payload.FileID))
}

type clearFileHistoryPayload struct {
	FileID       string `json:"fileId"`
	HttpFilePath string `json:"httpFilePath"`
}

func (s *httpService) handleClearFileHistory(w http.ResponseWriter, r *http.Request) {
	payload, ok := decodeJSONBody[clearFileHistoryPayload](w, r)
	if !ok {
		return
	}
	if err := s.app.ClearFileHistory(payload.FileID, payload.HttpFilePath); err != nil {
		writeServiceError(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type saveResponseFilePayload struct {
	RequestFilePath string `json:"requestFilePath"`
	ResponseJSON    string `json:"responseJson"`
}

func (s *httpService) handleSaveResponseFile(w http.ResponseWriter, r *http.Request) {
	payload, ok := decodeJSONBody[saveResponseFilePayload](w, r)
	if !ok {
		return
	}
	path, err := s.app.SaveResponseFile(payload.RequestFilePath, payload.ResponseJSON)
	writeTextOrError(w, path, err, http.StatusInternalServerError)
}

type saveResponseFileToRunLocationPayload struct {
	FileID       string `json:"fileId"`
	ResponseJSON string `json:"responseJson"`
}

func (s *httpService) handleSaveResponseFileToRunLocation(w http.ResponseWriter, r *http.Request) {
	payload, ok := decodeJSONBody[saveResponseFileToRunLocationPayload](w, r)
	if !ok {
		return
	}
	path, err := s.app.SaveResponseFileToRunLocation(payload.FileID, payload.ResponseJSON)
	writeTextOrError(w, path, err, http.StatusInternalServerError)
}

// --- Secret management handlers ---

func (s *httpService) handleListSecrets(w http.ResponseWriter, r *http.Request) {
	if _, ok := decodeJSONBody[struct{}](w, r); !ok {
		return
	}
	result, err := s.app.ListSecrets()
	writeJSONOrError(w, result, err, http.StatusInternalServerError)
}

type saveSecretPayload struct {
	Env   string `json:"env"`
	Key   string `json:"key"`
	Value string `json:"value"`
}

func (s *httpService) handleSaveSecret(w http.ResponseWriter, r *http.Request) {
	payload, ok := decodeJSONBody[saveSecretPayload](w, r)
	if !ok {
		return
	}
	result, err := s.app.SaveSecret(payload.Env, payload.Key, payload.Value)
	writeJSONOrError(w, result, err, http.StatusInternalServerError)
}

type deleteSecretPayload struct {
	Env string `json:"env"`
	Key string `json:"key"`
}

func (s *httpService) handleDeleteSecret(w http.ResponseWriter, r *http.Request) {
	payload, ok := decodeJSONBody[deleteSecretPayload](w, r)
	if !ok {
		return
	}
	result, err := s.app.DeleteSecret(payload.Env, payload.Key)
	writeJSONOrError(w, result, err, http.StatusInternalServerError)
}

type getSecretValuePayload struct {
	Env string `json:"env"`
	Key string `json:"key"`
}

func (s *httpService) handleGetSecretValue(w http.ResponseWriter, r *http.Request) {
	payload, ok := decodeJSONBody[getSecretValuePayload](w, r)
	if !ok {
		return
	}
	result, err := s.app.GetSecretValue(payload.Env, payload.Key)
	writeTextOrError(w, result, err, http.StatusInternalServerError)
}

func (s *httpService) handleGetVaultInfo(w http.ResponseWriter, r *http.Request) {
	if _, ok := decodeJSONBody[struct{}](w, r); !ok {
		return
	}
	result, err := s.app.GetVaultInfo()
	writeJSONOrError(w, result, err, http.StatusInternalServerError)
}

func (s *httpService) handleHasMasterPassword(w http.ResponseWriter, r *http.Request) {
	if _, ok := decodeJSONBody[struct{}](w, r); !ok {
		return
	}
	result, err := s.app.HasMasterPassword()
	writeJSONOrError(w, map[string]bool{"result": result}, err, http.StatusInternalServerError)
}

type setMasterPasswordPayload struct {
	Password string `json:"password"`
}

func (s *httpService) handleSetMasterPassword(w http.ResponseWriter, r *http.Request) {
	payload, ok := decodeJSONBody[setMasterPasswordPayload](w, r)
	if !ok {
		return
	}
	err := s.app.SetMasterPassword(payload.Password)
	writeNoContentOrError(w, err, http.StatusInternalServerError)
}

type verifyMasterPasswordPayload struct {
	Password string `json:"password"`
}

func (s *httpService) handleVerifyMasterPassword(w http.ResponseWriter, r *http.Request) {
	payload, ok := decodeJSONBody[verifyMasterPasswordPayload](w, r)
	if !ok {
		return
	}
	result, err := s.app.VerifyMasterPassword(payload.Password)
	writeJSONOrError(w, map[string]bool{"result": result}, err, http.StatusInternalServerError)
}

func (s *httpService) handleResetVault(w http.ResponseWriter, r *http.Request) {
	if _, ok := decodeJSONBody[struct{}](w, r); !ok {
		return
	}
	result, err := s.app.ResetVault()
	writeJSONOrError(w, result, err, http.StatusInternalServerError)
}

func (s *httpService) handleExportSecrets(w http.ResponseWriter, r *http.Request) {
	if _, ok := decodeJSONBody[struct{}](w, r); !ok {
		return
	}
	result, err := s.app.ExportSecrets()
	writeJSONOrError(w, result, err, http.StatusInternalServerError)
}

// --- Import handler ---

type importCollectionPayload struct {
	Path string `json:"path"`
}

func (s *httpService) handleImportCollection(w http.ResponseWriter, r *http.Request) {
	payload, ok := decodeJSONBody[importCollectionPayload](w, r)
	if !ok {
		return
	}
	result, err := s.app.ImportPaths([]string{payload.Path})
	writeJSONOrError(w, result, err, http.StatusInternalServerError)
}

type saveBinaryResponsePayload struct {
	RequestID string `json:"requestId"`
	// DestPath is accepted only so a non-empty value can be rejected with a
	// clear 400: honoring a client-supplied destination path would
	// let it write arbitrary files anywhere on disk the process can reach.
	// The service always writes to its own generated temp file instead.
	DestPath    string `json:"destPath"`
	Base64Body  string `json:"base64Body,omitempty"`
	ContentType string `json:"contentType,omitempty"`
	RequestURL  string `json:"requestUrl,omitempty"`
}

// errBadRequestBinary wraps an error that should map to 400 instead of the
// handler's default 500, used to distinguish client input errors (missing
// source, invalid base64, explicit destPath) from server-side write/lookup
// failures.
type errBadRequestBinary struct{ err error }

func (e errBadRequestBinary) Error() string { return e.err.Error() }
func (e errBadRequestBinary) Unwrap() error { return e.err }

// writeBinaryResponsePayload resolves the requested binary data (either from
// a prior request's stored response, or from an inline base64 body) and
// writes it to a service-generated, uniquely-named temp file (0600, via
// os.CreateTemp) so no caller-supplied path ever reaches a file API. It
// returns the generated path and errBadRequestBinary for client-input errors
// so the caller can map them to 400 instead of 500.
func (s *httpService) writeBinaryResponsePayload(payload saveBinaryResponsePayload) (string, error) {
	var data []byte
	switch {
	case payload.RequestID != "":
		body, exists := s.app.binaryResponseBytes(payload.RequestID)
		if !exists {
			return "", fmt.Errorf("no binary response stored for this request")
		}
		data = body
	case payload.Base64Body != "":
		decoded, err := decodeBase64Body(payload.Base64Body)
		if err != nil {
			return "", errBadRequestBinary{err}
		}
		data = decoded
	default:
		return "", errBadRequestBinary{fmt.Errorf("requestId or base64Body required")}
	}

	ext := hcl.ExtensionForContentType(payload.ContentType)
	f, err := os.CreateTemp("", "rawrequest-save-*"+ext)
	if err != nil {
		return "", fmt.Errorf("failed to create temp file: %w", err)
	}
	defer f.Close()

	if _, err := f.Write(data); err != nil {
		os.Remove(f.Name())
		return "", fmt.Errorf("failed to write temp file: %w", err)
	}
	return f.Name(), nil
}

func (s *httpService) handleSaveBinaryResponse(w http.ResponseWriter, r *http.Request) {
	payload, ok := decodeJSONBody[saveBinaryResponsePayload](w, r)
	if !ok {
		return
	}

	if payload.DestPath != "" {
		writeServiceError(w, http.StatusBadRequest, fmt.Errorf("destPath is no longer supported; the service always writes exports to a generated temp file"))
		return
	}

	path, err := s.writeBinaryResponsePayload(payload)
	if err != nil {
		status := http.StatusInternalServerError
		var badReq errBadRequestBinary
		if errors.As(err, &badReq) {
			status = http.StatusBadRequest
		}
		writeServiceError(w, status, err)
		return
	}
	writeServiceJSON(w, map[string]string{"path": path})
}
