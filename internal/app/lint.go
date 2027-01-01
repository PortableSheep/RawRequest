package app

import "rawrequest/internal/cli"

// LintHttp returns what the parser that runs requests makes of content: lines
// it ignores, directives it cannot use, unclosed scripts. The editor shows
// these next to its own checks, so what you see is what will run.
func (a *App) LintHttp(content string) []cli.Diagnostic {
	if len(content) > maxWorkspaceFileSize {
		return []cli.Diagnostic{}
	}
	out := cli.Lint(content, cli.LintOptions{SyntaxOnly: true})
	if out == nil {
		out = []cli.Diagnostic{}
	}
	return out
}
