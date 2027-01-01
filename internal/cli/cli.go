package cli

import (
	"flag"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Command represents the CLI command to execute
type Command string

const (
	CommandNone    Command = ""
	CommandRun     Command = "run"
	CommandList    Command = "list"
	CommandEnvs    Command = "envs"
	CommandLint    Command = "lint"
	CommandImport  Command = "import"
	CommandMCP     Command = "mcp"
	CommandService Command = "service"
	CommandLoad    Command = "load"
	CommandMock    Command = "mock"
	CommandVersion Command = "version"
	CommandHelp    Command = "help"
	CommandUnknown Command = "unknown"
)

// OutputFormat specifies how to format the response
type OutputFormat string

const (
	OutputJSON  OutputFormat = "json"
	OutputBody  OutputFormat = "body"
	OutputFull  OutputFormat = "full"
	OutputQuiet OutputFormat = "quiet"
)

// Options holds all CLI configuration
type Options struct {
	UnknownCommand string
	Command        Command
	File           string
	Args           []string // every positional argument
	RequestNames   []string
	// RequestIndexes select requests by position, as "rawrequest list" numbers them.
	RequestIndexes []int
	Root           string // where the search for environment files stops
	EnvironmentSet bool   // -e was given
	JSON           bool   // lint --json
	Strict         bool   // lint: warnings fail too
	Environment    string
	Variables      map[string]string
	Timeout        int
	Output         OutputFormat
	Verbose        bool
	NoScripts      bool
	// Run options
	DataFile    string
	Iterations  int
	Bail        bool
	ReportJUnit string
	ReportHTML  string
	// Import options
	OutputDir   string
	Force       bool
	Sync        bool // import: update earlier output from a changed OpenAPI document
	DryRun      bool // import --sync: report only
	ServiceAddr string
	ServiceSet  bool // --service was given explicitly
	ShowHelp    bool
	// Load test options
	LoadUsers         int
	LoadDuration      string // e.g. "30s", "2m"
	LoadRPS           int
	LoadRampUp        string // e.g. "10s"
	LoadFailRate      float64
	LoadAdaptive      bool
	LoadUsersSet      bool
	LoadDurationSet   bool
	LoadRPSSet        bool
	LoadRampUpSet     bool
	LoadFailRateSet   bool
	LoadAdaptiveSet   bool
	Workspace         string   // MCP workspace root
	AllowHosts        []string // MCP host allowlist
	AllowSecretStores bool     // MCP: let files read from 1Password, Vault and AWS
	// Mock options
	MockPort int
	MockHost string
	MockDB   string

	// Secret vault resolver
	SecretResolver SecretResolver
}

// Parse parses command line arguments and returns Options.
// Returns nil if the app should run in GUI mode.
func Parse(args []string) *Options {
	if len(args) < 2 {
		return nil // No arguments, run GUI
	}

	// Check if first argument is a command
	cmd := strings.ToLower(args[1])
	switch cmd {
	case "run", "list", "envs", "lint", "import", "mcp", "service", "load", "mock", "version", "help", "--help", "-h", "--version", "-v":
		// CLI mode
	default:
		// macOS passes -psn_... when launching the app from Finder.
		if strings.HasPrefix(cmd, "-") {
			return nil
		}
		return &Options{Command: CommandUnknown, UnknownCommand: args[1]}
	}

	opts := &Options{
		Variables:   make(map[string]string),
		Environment: "default",
		Output:      OutputFull,
		ServiceAddr: "127.0.0.1:7345",
	}

	// Handle simple commands
	switch cmd {
	case "version", "--version", "-v":
		opts.Command = CommandVersion
		return opts
	case "help", "--help", "-h":
		opts.Command = CommandHelp
		return opts
	}

	// "rawrequest service --help" must explain, not start a service.
	if slices.Contains(args[2:], "--help") || slices.Contains(args[2:], "-h") {
		opts.Command = CommandHelp
		return opts
	}

	opts.Command = Command(cmd)

	// MCP command: no file required, optional --env flag
	if opts.Command == CommandMCP {
		fs := flag.NewFlagSet("rawrequest-mcp", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		fs.StringVar(&opts.Environment, "env", "", "Default environment to use")
		fs.StringVar(&opts.Environment, "e", "", "Default environment (shorthand)")
		fs.StringVar(&opts.Workspace, "workspace", ".", "Workspace root for file discovery")
		fs.StringVar(&opts.Workspace, "w", ".", "Workspace root (shorthand)")
		fs.Var((*stringSlice)(&opts.AllowHosts), "allow-host", "Limit requests to this host (can be repeated)")
		fs.BoolVar(&opts.AllowSecretStores, "allow-secret-stores", false, "Let request files read from 1Password, Vault and AWS Secrets Manager")
		if len(args) > 2 {
			if err := fs.Parse(args[2:]); err != nil {
				opts.ShowHelp = true
			}
		}
		return opts
	}

	if opts.Command == CommandLoad {
		// Need at least a file argument
		if len(args) < 3 {
			opts.ShowHelp = true
			return opts
		}
		opts.File = args[2]

		fs := flag.NewFlagSet("rawrequest-load", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)

		var names stringSlice
		var vars stringSlice

		fs.Var(&names, "name", "Request name to load test (required)")
		fs.Var(&names, "n", "Request name (shorthand)")
		fs.StringVar(&opts.Environment, "env", "default", "Environment to use")
		fs.StringVar(&opts.Environment, "e", "default", "Environment (shorthand)")
		fs.Var(&vars, "var", "Set variable: key=value (can be repeated)")
		fs.Var(&vars, "V", "Set variable (shorthand)")
		fs.IntVar(&opts.LoadUsers, "users", 10, "Max concurrent users")
		fs.StringVar(&opts.LoadDuration, "duration", "30s", "Test duration (e.g. 30s, 2m)")
		fs.IntVar(&opts.LoadRPS, "rps", 0, "Target requests per second (0=unlimited)")
		fs.StringVar(&opts.LoadRampUp, "ramp-up", "", "Ramp-up time (e.g. 10s)")
		fs.Float64Var(&opts.LoadFailRate, "fail-rate", 0, "Failure rate threshold to abort (0.0-1.0)")
		fs.BoolVar(&opts.LoadAdaptive, "adaptive", false, "Enable adaptive load control")
		fs.StringVar((*string)(&opts.Output), "output", "full", "Output format: full|json|quiet")
		fs.StringVar((*string)(&opts.Output), "o", "full", "Output format (shorthand)")
		fs.StringVar(&opts.ServiceAddr, "service", opts.ServiceAddr, "Service URL (default: auto-start)")
		fs.IntVar(&opts.Timeout, "timeout", 30, "Per-request timeout in seconds")

		if len(args) > 3 {
			if err := fs.Parse(args[3:]); err != nil {
				opts.ShowHelp = true
				return opts
			}
		}

		opts.RequestNames = []string(names)
		for _, v := range vars {
			if idx := strings.Index(v, "="); idx > 0 {
				opts.Variables[v[:idx]] = v[idx+1:]
			}
		}
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "service":
				opts.ServiceSet = true
			case "users":
				opts.LoadUsersSet = true
			case "duration":
				opts.LoadDurationSet = true
			case "rps":
				opts.LoadRPSSet = true
			case "ramp-up":
				opts.LoadRampUpSet = true
			case "fail-rate":
				opts.LoadFailRateSet = true
			case "adaptive":
				opts.LoadAdaptiveSet = true
			}
		})

		return opts
	}

	if opts.Command == CommandMock {
		// Need at least a file argument
		if len(args) < 3 {
			opts.ShowHelp = true
			return opts
		}
		opts.File = args[2]

		fs := flag.NewFlagSet("rawrequest-mock", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)

		fs.IntVar(&opts.MockPort, "port", 8080, "Port to run the mock server on")
		fs.IntVar(&opts.MockPort, "p", 8080, "Port (shorthand)")
		fs.StringVar(&opts.MockHost, "host", "127.0.0.1", "Address to listen on (0.0.0.0 to share on the network)")
		fs.StringVar(&opts.MockDB, "db", "", "Path to SQLite database for dynamic CRUD/persistence")

		if len(args) > 3 {
			if err := fs.Parse(args[3:]); err != nil {
				opts.ShowHelp = true
				return opts
			}
		}
		return opts
	}

	if opts.Command == CommandService {
		fs := flag.NewFlagSet("rawrequest-service", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		fs.StringVar(&opts.ServiceAddr, "addr", opts.ServiceAddr, "Address to bind service (host:port)")
		if len(args) > 2 {
			if err := fs.Parse(args[2:]); err != nil {
				opts.ShowHelp = true
			}
		}
		return opts
	}

	// Parse remaining arguments
	fs := flag.NewFlagSet("rawrequest", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	var names stringSlice
	var vars stringSlice

	fs.Var(&names, "name", "Request name to execute (can be repeated)")
	fs.Var(&names, "n", "Request name to execute (shorthand)")
	fs.StringVar(&opts.Environment, "env", "default", "Environment to use")
	fs.StringVar(&opts.Environment, "e", "default", "Environment to use (shorthand)")
	fs.Var(&vars, "var", "Set variable: key=value (can be repeated)")
	fs.Var(&vars, "V", "Set variable (shorthand)")
	fs.IntVar(&opts.Timeout, "timeout", 30, "Request timeout in seconds")
	fs.StringVar((*string)(&opts.Output), "output", "full", "Output format: json|body|full|quiet")
	fs.StringVar((*string)(&opts.Output), "o", "full", "Output format (shorthand)")
	fs.BoolVar(&opts.Verbose, "verbose", false, "Show request details")
	fs.BoolVar(&opts.NoScripts, "no-scripts", false, "Disable pre/post scripts")
	fs.StringVar(&opts.Root, "root", "", "Top folder to search for environment files (default: the git repository)")
	switch opts.Command {
	case CommandRun:
		fs.StringVar(&opts.DataFile, "data", "", "CSV or JSON file with one row of variables per iteration")
		fs.IntVar(&opts.Iterations, "iterations", 1, "Number of times to run everything")
		fs.BoolVar(&opts.Bail, "bail", false, "Stop at the first failure")
		fs.StringVar(&opts.ReportJUnit, "report-junit", "", "Write a JUnit XML report to this file")
		fs.StringVar(&opts.ReportHTML, "report-html", "", "Write an HTML report to this file")
		fs.Var((*intSlice)(&opts.RequestIndexes), "index", "Position of a request in the file, as 'rawrequest list' shows it (can be repeated)")
	case CommandLint:
		fs.BoolVar(&opts.JSON, "json", false, "Print the findings as JSON")
		fs.BoolVar(&opts.Strict, "strict", false, "Exit with 1 for warnings too")
	case CommandImport:
		fs.StringVar(&opts.OutputDir, "dir", ".", "Folder for the .http files")
		fs.BoolVar(&opts.Force, "force", false, "Replace existing files")
		fs.BoolVar(&opts.Sync, "sync", false, "Update earlier output from a changed OpenAPI document")
		fs.BoolVar(&opts.DryRun, "dry-run", false, "With --sync, report the changes without writing them")
	}

	var err error
	if opts.Args, err = parseMixed(fs, args[2:]); err != nil || len(opts.Args) == 0 {
		if err == nil {
			fmt.Fprintf(os.Stderr, "Error: %s needs a file\n", cmd)
		}
		opts.ShowHelp = true
		return opts
	}
	opts.File = opts.Args[0]
	fs.Visit(func(f *flag.Flag) {
		opts.EnvironmentSet = opts.EnvironmentSet || f.Name == "env" || f.Name == "e"
	})
	if opts.Command != CommandRun && opts.Command != CommandImport && opts.Command != CommandLint && len(opts.Args) > 1 {
		fmt.Fprintf(os.Stderr, "Error: %s takes one file\n", cmd)
		opts.ShowHelp = true
		return opts
	}
	if opts.Output != OutputFull && opts.Output != OutputJSON && opts.Output != OutputBody && opts.Output != OutputQuiet {
		fmt.Fprintf(os.Stderr, "Error: unknown output format %q (use json, body, full or quiet)\n", opts.Output)
		opts.ShowHelp = true
		return opts
	}

	opts.RequestNames = []string(names)

	// Parse variables
	for _, v := range vars {
		if idx := strings.Index(v, "="); idx > 0 {
			key := v[:idx]
			value := v[idx+1:]
			opts.Variables[key] = value
		}
	}

	return opts
}

// parseMixed parses flags that may come before, between or after positional
// arguments, and returns the latter.
func parseMixed(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return positional, nil
		}
		positional = append(positional, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

// stringSlice is a flag.Value that collects multiple string values
type stringSlice []string

func (s *stringSlice) String() string {
	return strings.Join(*s, ", ")
}

func (s *stringSlice) Set(value string) error {
	*s = append(*s, value)
	return nil
}

type intSlice []int

func (s *intSlice) String() string { return fmt.Sprint([]int(*s)) }

func (s *intSlice) Set(value string) error {
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 {
		return fmt.Errorf("%q is not a position; use a number from 'rawrequest list'", value)
	}
	*s = append(*s, n)
	return nil
}

// PrintHelp prints the CLI usage information
func PrintHelp(version string) {
	fmt.Printf(`RawRequest %s - HTTP Client

Usage:
  rawrequest                          Launch GUI
  rawrequest run <file|folder>... [options]
                                      Execute requests from .http files
  rawrequest load <file> [options]    Run load tests against requests
  rawrequest mock <file> [options]    Start an instant dynamic mock server from an .http file
  rawrequest list <file>              List all named requests in a file
  rawrequest envs <file>              List environments defined in a file
  rawrequest lint <file|folder>... [--json] [--strict]
                                      Check .http files for mistakes without
                                      sending anything (exit code 1 on errors)
  rawrequest import <path>... [options]
                                      Convert Postman, Insomnia, Bruno or OpenAPI
                                      exports into .http files
  rawrequest mcp [options]            Start MCP server for AI assistant integration
  rawrequest service [options]        Start local HTTP backend service
  rawrequest version                  Show version
  rawrequest help                     Show this help

Run Options:
  -n, --name <name>      Request name to execute (can be repeated for chains)
                         If omitted, executes all requests in the file
  --index <number>       Request by its position, as 'rawrequest list' numbers
                         them; for requests without a name (can be repeated)
  -e, --env <env>        Environment to use (default: "default")
  --root <folder>        Top folder to search for environment files such as
                         http-client.env.json (default: the git repository,
                         or else only the file's own folder)
  -V, --var <key=value>  Set variable (can be repeated)
  --timeout <seconds>    Request timeout in seconds (default: 30)
  -o, --output <format>  Output format: json|body|full|quiet (default: full)
  --verbose              Show request details before execution
  --no-scripts           Disable pre/post scripts
  --data <file>          CSV or JSON rows; runs once per row with its values as
                         variables
  --iterations <n>       Run everything n times (default: 1)
  --bail                 Stop at the first failure
  --report-junit <file>  Write a JUnit XML report, for CI systems
  --report-html <file>   Write a readable HTML report
  Secrets are removed from reports.

Import Options:
  --dir <folder>         Where to write the .http files (default: .)
  --force                Replace existing files
  --sync                 Update the .http files of an earlier OpenAPI import:
                         adds new operations, updates changed request lines and
                         marks removed ones. Your edits are kept.
  --dry-run              With --sync, show what would change and write nothing

Load Test Options:
  -n, --name <name>      Request name to load test (required)
  -e, --env <env>        Environment to use (default: "default")
  -V, --var <key=value>  Set variable (can be repeated)
  --users <n>            Max concurrent users (default: 10)
  --duration <duration>  Test duration (e.g. 30s, 2m; default: 30s)
  --rps <n>              Target requests per second (0=unlimited)
  --ramp-up <duration>   Ramp-up time to reach max users
  --fail-rate <0.0-1.0>  Failure rate threshold to abort
  --adaptive             Enable adaptive load control
  -o, --output <format>  Output: full|json|quiet (default: full)
  --service <host:port>  Use a running service instead of starting one. Its token
                         is read from $RAWREQUEST_SERVICE_TOKEN

Mock Options:
  -p, --port <n>         Port to run the mock server on (default: 8080)
  --host <address>       Address to listen on (default: 127.0.0.1; use 0.0.0.0 to
                         let other devices connect)
  --db <path>            Path to SQLite database for dynamic CRUD/persistence

Service Options:
  --addr <host:port>     Address to bind (default: 127.0.0.1:7345)
  Callers must send "Authorization: Bearer <token>". The token is printed at
  startup, or set it with $RAWREQUEST_SERVICE_TOKEN.

MCP Options:
  -e, --env <env>        Default environment for requests
  -w, --workspace <dir>  Only .http files in this folder can be used (default: .)
  --allow-host <host>    Limit requests to this host, e.g. api.example.com or
                         *.example.com (can be repeated; default: any host)
  --allow-secret-stores  Let request files use {{secret:op://…}}, vault:// and
                         aws-sm:// references (default: refused)

Output Formats:
  json    JSON response with status, headers, body, and timing.
          Shape is conditional on the run: a single request with no
          @depends chain prints one JSON object; a run that expands to
          multiple requests (via @depends and/or repeated -n) prints a
          JSON array ordered dependencies-first, with the last requested
          request last. With several files or iterations: an array of
          {file, iteration, results}.
  body    Response body only
  full    Human-readable format with status and body
  quiet   No output, exit code only (0=success, 1=failure or failed assert)

Examples:
  # Run a specific named request
  rawrequest run api.http -n "login"

  # Run multiple chained requests
  rawrequest run api.http -n "login" -n "getProfile"

  # Run with a different environment
  rawrequest run api.http -n "getUsers" -e production

  # Set variables
  rawrequest run api.http -n "createUser" -V "username=john" -V "email=john@example.com"

  # Get just the response body (useful for piping)
  rawrequest run api.http -n "getData" -o body | jq .

  # Run a folder in CI, once per row of test data
  rawrequest run tests/ --data users.csv --report-junit report.xml

  # Convert a Postman collection and its environment
  rawrequest import shop.postman_collection.json dev.postman_environment.json

  # List all requests in a file
  rawrequest list api.http

  # List environments
  rawrequest envs api.http

  # Run a load test
  rawrequest load api.http -n "getUsers" --users 50 --duration 60s --rps 200

  # Load test with adaptive control
  rawrequest load api.http -n "search" --users 100 --duration 2m --adaptive

  # Start an instant mock server on port 8080
  rawrequest mock api.http -p 8080

  # Start a mock server backed by SQLite for dynamic state/CRUD
  rawrequest mock api.http -p 3000 --db users.db

  # Start MCP server for AI assistants (Copilot, Claude, etc.)
  rawrequest mcp
  rawrequest mcp --env dev

  # Start HTTP backend service
  rawrequest service
  rawrequest service --addr 127.0.0.1:8080

`, version)
}

// PrintVersion prints just the version string
func PrintVersion(version string) {
	fmt.Printf("RawRequest %s\n", version)
}
