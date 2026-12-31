package cli

import "testing"

func TestHelpFlagNeverRunsTheCommand(t *testing.T) {
	for _, cmd := range []string{"run", "load", "mock", "import", "mcp", "service", "list", "envs"} {
		for _, args := range [][]string{{"--help"}, {"-h"}, {"api.http", "--help"}} {
			opts := Parse(append([]string{"rawrequest", cmd}, args...))
			if opts == nil || opts.Command != CommandHelp {
				t.Errorf("%s %v: got %+v, want help", cmd, args, opts)
			}
		}
	}
}
