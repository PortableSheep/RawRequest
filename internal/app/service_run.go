package app

import (
	"net/http"

	"rawrequest/internal/engine"
)

func (s *httpService) handleRun(w http.ResponseWriter, r *http.Request) {
	payload, ok := decodeJSONBody[runPayload](w, r)
	if !ok {
		return
	}
	result, err := s.app.run(payload)
	writeJSONOrError(w, result, err, http.StatusBadRequest)
}

type startLoadTestPayload struct {
	runPayload
	LoadConfigJSON string `json:"loadConfigJson"`
}

func (s *httpService) handleStartLoadTest(w http.ResponseWriter, r *http.Request) {
	payload, ok := decodeJSONBody[startLoadTestPayload](w, r)
	if !ok {
		return
	}
	writeNoContentOrError(w, s.app.startLoadTest(payload.runPayload, payload.LoadConfigJSON), http.StatusBadRequest)
}

type sessionSendPayload struct {
	ID      string `json:"id"`
	Message string `json:"message"`
}

func (s *httpService) handleSessionSend(w http.ResponseWriter, r *http.Request) {
	payload, ok := decodeJSONBody[sessionSendPayload](w, r)
	if !ok {
		return
	}
	writeNoContentOrError(w, s.app.sendToSession(payload.ID, payload.Message), http.StatusConflict)
}

type sessionScopePayload struct {
	FileID   string `json:"fileId"`
	FilePath string `json:"filePath"`
}

func (p sessionScopePayload) jarKey() string {
	return runPayload{FileID: p.FileID, FilePath: p.FilePath}.jarKey()
}

func (s *httpService) handleListCookies(w http.ResponseWriter, r *http.Request) {
	payload, ok := decodeJSONBody[sessionScopePayload](w, r)
	if !ok {
		return
	}
	writeServiceJSON(w, s.app.cookieJar(payload.jarKey()).List())
}

// handleClearSession forgets a file's cookies and all cached OAuth tokens.
func (s *httpService) handleClearSession(w http.ResponseWriter, r *http.Request) {
	payload, ok := decodeJSONBody[sessionScopePayload](w, r)
	if !ok {
		return
	}
	s.app.cookieJar(payload.jarKey()).Clear()
	engine.ClearOAuthTokens()
	w.WriteHeader(http.StatusNoContent)
}
