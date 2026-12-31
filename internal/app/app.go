package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"sync"

	bbs "rawrequest/internal/binarybodystore"
	cr "rawrequest/internal/cancelregistry"
	"rawrequest/internal/engine"
	"rawrequest/internal/importers"
	po "rawrequest/internal/procowner"
	sls "rawrequest/internal/scriptlogstore"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

type WindowState struct {
	X         int  `json:"x"`
	Y         int  `json:"y"`
	Width     int  `json:"width"`
	Height    int  `json:"height"`
	Maximized bool `json:"maximized"`
}

type App struct {
	ctx               context.Context
	serviceMu         sync.Mutex
	service           ServiceConnection
	jars              map[string]*engine.CookieJar
	jarsMu            sync.Mutex
	liveSessions      map[string]chan string
	liveMu            sync.Mutex
	cancels           *cr.Registry
	scriptLogs        *sls.Store
	eventBroker       *appEventBroker
	secretVault       *SecretVault
	secretVaultOnce   sync.Once
	secretVaultErr    error
	managedService    *po.Owner
	examplesFS        fs.FS
	binaryBodies      *bbs.Store
	windowStateMu     sync.Mutex
	cachedWindowState WindowState
	watchedFiles      map[string]watchedFileState
	watchedFilesMu    sync.Mutex
	unsavedMu         sync.Mutex
	unsavedChanges    bool
	shutdownOnce      sync.Once
	shutdownErr       error
	stopMockServerFn  func() error
	stopManagedSvcFn  func() error
	saveWindowStateFn func() error
}

const (
	scriptLogEventName = "script-log"
	maxScriptLogs      = 500
)

// ScriptLogEntry is the Wails-bound representation of a single script log
// line. It is a type alias for internal/scriptlogstore.Entry, which owns
// the actual storage/buffering logic, so JSON marshaling and existing
// callers (frontend bindings, service_server.go) are unaffected by the
// extraction.
type ScriptLogEntry = sls.Entry

func NewApp(examplesFS ...fs.FS) *App {
	a := &App{
		jars:           make(map[string]*engine.CookieJar),
		liveSessions:   make(map[string]chan string),
		cancels:        cr.New(),
		scriptLogs:     sls.New(maxScriptLogs),
		eventBroker:    newAppEventBroker(),
		managedService: po.New(),
		binaryBodies:   bbs.New(),
		watchedFiles:   make(map[string]watchedFileState),
	}
	if len(examplesFS) > 0 {
		a.examplesFS = examplesFS[0]
	}
	a.stopMockServerFn = a.StopMockServer
	a.stopManagedSvcFn = a.stopManagedService
	a.saveWindowStateFn = a.SaveWindowState
	return a
}

func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx
	// Best-effort install-state migrations. Runs in a goroutine so a slow
	// or hung migration cannot delay Wails initialization.
	go a.runStartupMigrations(ctx)
}

func (a *App) OnDomReady(ctx context.Context) {
	a.RestoreWindowState()

	if a.IsFirstRun() {
		fmt.Println("First run detected")
	}

	go a.trackWindowState(ctx)
	go a.startFileWatcher(ctx)

	// Show window once assets are loaded to prevent blank startup flashes
	runtime.WindowShow(ctx)
}

// OnBeforeClose is defined in quit.go: it blocks the close while the
// frontend reports unsaved changes so the in-app dialog can resolve them.

func (a *App) Shutdown(_ context.Context) {
	_ = a.shutdown()
}

func (a *App) shutdown() error {
	a.shutdownOnce.Do(func() {
		a.shutdownErr = errors.Join(
			runCleanupStep(a.stopMockServerFn),
			runCleanupStep(a.stopManagedSvcFn),
			runCleanupStep(a.saveWindowStateFn),
		)
	})
	return a.shutdownErr
}

func runCleanupStep(fn func() error) error {
	if fn == nil {
		return nil
	}
	return fn()
}

// ImportCollection imports a Postman or Bruno collection from the given path
// and returns the generated .http file contents.
func (a *App) ImportCollection(path string) (importers.ImportResult, error) {
	result, err := importers.ImportFromPath(path)
	if err != nil {
		return importers.ImportResult{}, err
	}
	return *result, nil
}
