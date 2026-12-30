package app

import (
	"context"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// quitPromptEvent is emitted when the window close is blocked because the
// frontend reports unsaved changes. The frontend shows its own dialog and
// then calls QuitApp (or lets the user cancel).
const quitPromptEvent = "app-quit-unsaved-changes"

// SetUnsavedChanges records whether the frontend currently has unsaved file
// changes. It is bound to JS so OnBeforeClose can decide whether closing the
// window should first prompt the user.
func (a *App) SetUnsavedChanges(dirty bool) {
	a.unsavedMu.Lock()
	a.unsavedChanges = dirty
	a.unsavedMu.Unlock()
}

func (a *App) hasUnsavedChanges() bool {
	a.unsavedMu.Lock()
	defer a.unsavedMu.Unlock()
	return a.unsavedChanges
}

// QuitApp closes the application. The frontend calls this after the user has
// resolved the unsaved-changes prompt (saved everything or chose to discard).
func (a *App) QuitApp() {
	a.SetUnsavedChanges(false)
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}

// OnBeforeClose blocks the window close while the frontend reports unsaved
// changes, giving the in-app dialog a chance to save or discard first.
func (a *App) OnBeforeClose(_ context.Context) bool {
	if a.hasUnsavedChanges() {
		a.emitEvent(quitPromptEvent, map[string]any{"unsaved": true})
		return true
	}
	_ = a.shutdown()
	return false
}
