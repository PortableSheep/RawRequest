package app

import "rawrequest/internal/cli"

// GetWorkspaceEnv returns the environments and variables that the files
// around filePath define (see cli.LoadWorkspaceEnv), for the editor's
// environment list, completion and linting. Private values are masked; the
// real ones are only read when a request runs.
func (a *App) GetWorkspaceEnv(filePath, workspaceRoot string) *cli.WorkspaceEnv {
	return cli.LoadWorkspaceEnv(filePath, workspaceRoot, nil).Masked()
}
