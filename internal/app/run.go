package app

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	goruntime "runtime"
	"strings"

	"rawrequest/internal/cli"
	"rawrequest/internal/engine"
)

// runPayload describes one execution from the desktop UI or `rawrequest load`.
// Placeholders are resolved here, so secrets never pass through the webview.
type runPayload struct {
	ID           string                       `json:"id"`
	FileID       string                       `json:"fileId"`   // identifies unsaved tabs
	FilePath     string                       `json:"filePath"` // empty for unsaved tabs
	Environment  string                       `json:"environment"`
	Variables    map[string]string            `json:"variables"`
	Environments map[string]map[string]string `json:"environments"`
	// WorkspaceRoot is the folder open in the sidebar, if the file is in it.
	WorkspaceRoot string `json:"workspaceRoot"`
	// Overrides were typed by the user (-V); Session holds values captured by
	// scripts in earlier runs, which are never expanded further.
	Overrides map[string]string `json:"overrides"`
	Session   map[string]string `json:"session"`
	Requests  []cli.Request     `json:"requests"`
	Index     int               `json:"index"`
	// Indexes, when set, runs all of these; Index is then the last of them.
	Indexes []int `json:"indexes"`
	// Live keeps a WebSocket open for messages sent via /v1/session-send.
	Live bool `json:"live"`
}

func (p runPayload) selected() (cli.Request, error) {
	if p.Index < 0 || p.Index >= len(p.Requests) {
		return cli.Request{}, errors.New("no request at that index")
	}
	for _, i := range p.Indexes {
		if i < 0 || i >= len(p.Requests) {
			return cli.Request{}, errors.New("no request at that index")
		}
	}
	return p.Requests[p.Index], nil
}

type runStep struct {
	Index int `json:"index"`
	cli.ResponseResult
}

type runResult struct {
	Steps []runStep `json:"steps"`
	// Session is every value scripts have set for this file, to be passed
	// back on the next run.
	Session map[string]string `json:"session"`
}

func (a *App) newRunner(p runPayload) *cli.Runner {
	runner := cli.NewRunner(&cli.Options{File: p.FilePath, Environment: p.Environment, Variables: p.Overrides}, Version)
	runner.LoadFile(&cli.ParsedHttpFile{Variables: p.Variables, Environments: p.Environments})
	runner.UseWorkspace(p.WorkspaceRoot, nil)
	runner.RestoreScriptVariables(p.Session)
	runner.SetJar(a.cookieJar(p.jarKey()))
	if vault, err := a.getSecretVault(); err == nil {
		runner.SetSecretResolver(vault)
	}
	return runner
}

// run executes a request with its @depends chain.
func (a *App) run(p runPayload) (runResult, error) {
	if _, err := p.selected(); err != nil {
		return runResult{}, err
	}
	ctx, release := a.cancels.Track(context.Background(), p.ID)
	defer release()

	runner := a.newRunner(p)
	runner.SetContext(ctx)
	runner.SetLogCallback(a.appendScriptLog)
	in := engine.Input{
		OpenBrowser: openBrowser,
		ReadBody: func(ctx context.Context, resp *http.Response) ([]byte, error) {
			return a.readBodyWithProgress(ctx, resp, p.ID)
		},
		OnStream: func(m engine.StreamMessage) {
			a.emitEvent("request:stream", map[string]any{"requestId": p.ID, "kind": m.Kind, "data": m.Data, "time": m.Time, "interactive": m.Interactive})
		},
	}
	if p.Live {
		outgoing, closeSession := a.openSession(p.ID)
		defer closeSession()
		in.Outgoing = outgoing
	}
	runner.SetTransport(in)

	out := runResult{Steps: []runStep{}}
	seeds := []int{p.Index}
	if len(p.Indexes) > 0 {
		seeds = p.Indexes
	}
	_, err := cli.RunRequests(p.Requests, runner, seeds, func(index int, res cli.ResponseResult) {
		if res.IsBinary {
			res.Body = base64.StdEncoding.EncodeToString(res.RawBody())
			if index == p.Index {
				a.storeBinaryBody(p.ID, res.RawBody())
			}
		}
		out.Steps = append(out.Steps, runStep{Index: index, ResponseResult: res})
	})
	out.Session = runner.ScriptVariables()
	return out, err
}

// jarKey scopes cookies to a file, so two APIs never see each other's.
func (p runPayload) jarKey() string {
	if p.FilePath != "" {
		return p.FilePath
	}
	return "tab:" + p.FileID
}

func (a *App) cookieJar(key string) *engine.CookieJar {
	a.jarsMu.Lock()
	defer a.jarsMu.Unlock()
	if a.jars[key] == nil {
		a.jars[key] = engine.NewCookieJar()
	}
	return a.jars[key]
}

// openSession registers a live WebSocket so messages can reach it.
func (a *App) openSession(id string) (<-chan string, func()) {
	ch := make(chan string, 16)
	a.liveMu.Lock()
	a.liveSessions[id] = ch
	a.liveMu.Unlock()
	return ch, func() {
		a.liveMu.Lock()
		delete(a.liveSessions, id)
		a.liveMu.Unlock()
	}
}

func (a *App) sendToSession(id, message string) error {
	a.liveMu.Lock()
	defer a.liveMu.Unlock()
	ch, ok := a.liveSessions[id]
	if !ok {
		return errors.New("this connection is no longer open")
	}
	select {
	case ch <- message:
		return nil
	default:
		return errors.New("the connection is not keeping up; try again")
	}
}

func openBrowser(target string) error {
	if !strings.HasPrefix(target, "https://") && !strings.HasPrefix(target, "http://") {
		return fmt.Errorf("refusing to open %q", target)
	}
	switch goruntime.GOOS {
	case "darwin":
		return exec.Command("open", target).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", target).Start()
	default:
		return exec.Command("xdg-open", target).Start()
	}
}
