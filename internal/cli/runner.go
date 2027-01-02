package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"rawrequest/internal/engine"
	"rawrequest/internal/mockserver"
	"rawrequest/internal/schemacheck"
	sr "rawrequest/internal/scriptruntime"
	"rawrequest/internal/secretproviders"
)

// SecretResolver can retrieve secret values by environment and key.
type SecretResolver interface {
	GetSecret(env, key string) (string, error)
}

// ScriptLogEntry represents a single log entry from a script execution.
type ScriptLogEntry struct {
	Timestamp string `json:"timestamp"`
	Level     string `json:"level"`
	Source    string `json:"source"`
	Message   string `json:"message"`
}

// Runner executes the requests of one .http file. It is the only execution
// path: the desktop app, CLI and MCP server all use it.
type Runner struct {
	stopOnFailure  bool
	variables      map[string]string // set at run time; see variables.go
	scriptSet      map[string]bool   // which of variables came from scripts
	assigned       map[string]bool   // which of scriptSet this run assigned
	envVars        map[string]string
	envProfiles    map[string]map[string]string
	fileVars       map[string]string
	responseVars   map[string]string
	usedSecrets    map[string]bool
	verbose        bool
	noScripts      bool
	timeout        time.Duration
	scriptTimeout  time.Duration
	version        string
	secretResolver SecretResolver
	secretFile     string
	baseDir        string
	environment    string
	logCallback    func(level, source, message string)
	ctx            context.Context
	jar            *engine.CookieJar
	transport      engine.Input
	// AllowSecretStores lets a confined runner resolve {{secret:op://…}},
	// vault:// and aws-sm:// references. Unconfined runners always may.
	AllowSecretStores bool
	specs             map[string]*schemacheck.Spec // @openapi documents, by path
	secretStore       *secretproviders.Resolver
	secretProblem     string // why the last external secret could not be read
	wsRoot            string
	wsRead            func(string) ([]byte, error)
	external          map[string]*externalRun // other files' requests, by "path#name"
}

// NewRunner creates a runner for opts.File. Call LoadFile to add the file's
// own variables.
func NewRunner(opts *Options, version string) *Runner {
	r := &Runner{
		variables:    map[string]string{},
		scriptSet:    map[string]bool{},
		assigned:     map[string]bool{},
		envVars:      map[string]string{},
		responseVars: map[string]string{},
		usedSecrets:  map[string]bool{},
		verbose:      opts.Verbose,
		noScripts:    opts.NoScripts,
		timeout:      time.Duration(opts.Timeout) * time.Second,
		version:      version,
		environment:  opts.Environment,
		secretFile:   opts.File,
		ctx:          context.Background(),
		jar:          engine.NewCookieJar(),
	}
	if opts.File != "" {
		r.baseDir = filepath.Dir(opts.File)
	}
	for k, v := range opts.Variables {
		r.variables[k] = v
	}
	return r
}

// ResponseResult holds the result of an HTTP request
type ResponseResult struct {
	RequestName  string            `json:"requestName,omitempty"`
	Line         int               `json:"line,omitempty"` // of the request line in its file
	Method       string            `json:"method"`
	URL          string            `json:"url"`
	Status       int               `json:"status"`
	StatusText   string            `json:"statusText"`
	Headers      map[string]string `json:"headers"`
	Body         string            `json:"body"`
	ResponseTime int64             `json:"responseTime"`
	Timing       TimingInfo        `json:"timing"`
	Size         int64             `json:"size"`
	Error        string            `json:"error,omitempty"`
	Cancelled    bool              `json:"cancelled,omitempty"`
	Skipped      bool              `json:"skipped,omitempty"`
	// Source is the other file this step came from, as @depends wrote it
	// ("../auth/login.http"). Empty for the file being run.
	Source string `json:"source,omitempty"`
	// StatusExpected is set when an @expect on the status passed: the file
	// asked for this status, so a 4xx or 5xx is then not a failure.
	StatusExpected bool                 `json:"statusExpected,omitempty"`
	Warnings       []string             `json:"warnings,omitempty"`
	Redirects      []engine.Redirect    `json:"redirects,omitempty"`
	Request        *SentRequest         `json:"request,omitempty"`
	ScriptLogs     []ScriptLogEntry     `json:"scriptLogs,omitempty"`
	Assertions     []sr.AssertionResult `json:"assertions,omitempty"`
	IsBinary       bool                 `json:"isBinary,omitempty"`
	ContentType    string               `json:"contentType,omitempty"`
	rawBody        []byte               // raw bytes for binary responses (not serialised)
	report         *ResponseResult      // redacted copy for shared reports
}

// TimingInfo contains request timing breakdown
type TimingInfo struct {
	DNSLookup       int64 `json:"dnsLookup"`
	TCPConnect      int64 `json:"tcpConnect"`
	TLSHandshake    int64 `json:"tlsHandshake"`
	TimeToFirstByte int64 `json:"timeToFirstByte"`
	ContentTransfer int64 `json:"contentTransfer"`
	Total           int64 `json:"total"`
}

// Run executes the CLI command
func Run(opts *Options, version string) int {
	if opts.ShowHelp {
		fmt.Fprintln(os.Stderr, "Run 'rawrequest help' for usage.")
		return 2
	}
	switch opts.Command {
	case CommandVersion:
		PrintVersion(version)
		return 0
	case CommandHelp:
		PrintHelp(version)
		return 0
	case CommandUnknown:
		fmt.Fprintf(os.Stderr, "Error: unknown command %q. Run 'rawrequest help' for usage.\n", opts.UnknownCommand)
		return 2
	case CommandImport:
		return runImport(opts)
	case CommandList:
		return runList(opts)
	case CommandEnvs:
		return runEnvs(opts)
	case CommandLint:
		return runLint(opts)
	case CommandRun:
		return runRequests(opts, version)
	case CommandLoad:
		return RunLoadTest(opts, version)
	case CommandMock:
		return RunMockServer(opts)
	default:
		PrintHelp(version)
		return 1
	}
}

// RunMockServer starts the mock server in CLI mode
func RunMockServer(opts *Options) int {
	content, err := os.ReadFile(opts.File)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error reading file: %v\n", err)
		return 1
	}

	parsed := ParseHttpFile(string(content))
	if len(parsed.Requests) == 0 {
		fmt.Fprintf(os.Stderr, "Error: no requests found in %s\n", opts.File)
		return 1
	}

	var mockReqs []mockserver.MockRequest
	for _, req := range parsed.Requests {
		if req.IsMock {
			mockReqs = append(mockReqs, mockserver.MockRequest{
				Name:       req.Name,
				Method:     req.Method,
				URL:        req.URL,
				Headers:    req.Headers,
				Body:       req.Body,
				PreScript:  req.PreScript,
				PostScript: req.PostScript,
			})
		}
	}

	if len(mockReqs) == 0 {
		fmt.Fprintf(os.Stderr, "Error: no mock endpoint definitions found in %s (use the @mock annotation to mark a request block as a mock endpoint)\n", opts.File)
		return 1
	}

	if opts.MockHost != "" {
		mockserver.BindHost = opts.MockHost
	}
	if err := mockserver.StartMockServer(opts.File, opts.MockPort, opts.MockDB, mockReqs); err != nil {
		fmt.Fprintf(os.Stderr, "Error starting mock server: %v\n", err)
		return 1
	}
	return 0
}

func runList(opts *Options) int {
	content, err := os.ReadFile(opts.File)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error reading file: %s\n", err)
		return 1
	}

	parsed := ParseHttpFile(string(content))
	summaries := parsed.ListRequests()

	if len(summaries) == 0 {
		fmt.Println("No requests found in file")
		return 0
	}

	fmt.Printf("Requests in %s:\n\n", opts.File)
	for _, s := range summaries {
		group := ""
		if s.Group != "" {
			group = fmt.Sprintf(" [%s]", s.Group)
		}
		fmt.Printf("  %d. %s %s %s%s\n", s.Index, s.Method, s.URL, s.Name, group)
	}
	return 0
}

func runEnvs(opts *Options) int {
	content, err := os.ReadFile(opts.File)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error reading file: %s\n", err)
		return 1
	}

	// Private values are masked: this output ends up in terminals and logs.
	ws := LoadWorkspaceEnv(opts.File, opts.Root, nil)
	parsed := ws.Masked().MergeInto(ParseHttpFile(string(content)))
	envs := parsed.ListEnvironments()

	if opts.Output == OutputJSON {
		data, _ := json.MarshalIndent(map[string]any{"environments": parsed.Environments, "variables": parsed.Variables, "files": ws.Files}, "", "  ")
		fmt.Println(string(data))
		return 0
	}
	if len(envs) == 0 {
		fmt.Println("No environments defined in file")
		return 0
	}

	fmt.Printf("Environments in %s:\n\n", opts.File)
	for _, file := range ws.Files {
		fmt.Printf("  (includes %s)\n", file)
	}
	for _, env := range envs {
		vars := parsed.Environments[env]
		fmt.Printf("  %s:\n", env)
		keys := make([]string, 0, len(vars))
		for k := range vars {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := vars[k]
			// Truncate long values
			display := v
			if len(display) > 50 {
				display = display[:47] + "..."
			}
			fmt.Printf("    %s = %s\n", k, display)
		}
	}
	return 0
}

// RawBody returns the response bytes as received.
func (r ResponseResult) RawBody() []byte { return r.rawBody }

// Failed reports whether the step should fail a run: it errored, returned an
// HTTP error status, or had a failing assertion.
func (r ResponseResult) Failed() bool {
	return r.Error != "" || r.Status >= 400 && !r.StatusExpected || r.FailedAssertions() > 0
}

// FailedAssertions returns how many script assertions did not pass.
func (r ResponseResult) FailedAssertions() int {
	failed := 0
	for _, a := range r.Assertions {
		if !a.Passed {
			failed++
		}
	}
	return failed
}

// SetSecretResolver sets the secret resolver for {{secret:KEY}} placeholders.
func (r *Runner) SetSecretResolver(sr SecretResolver) {
	r.secretResolver = sr
}

// SetLogCallback sets the callback for script log output.
func (r *Runner) SetLogCallback(fn func(level, source, message string)) {
	r.logCallback = fn
}

// SetContext makes requests and scripts stop when ctx is cancelled.
func (r *Runner) SetContext(ctx context.Context) { r.ctx = ctx }

// SetJar shares a cookie jar between runners.
func (r *Runner) SetJar(jar *engine.CookieJar) { r.jar = jar }

// SetTransport installs host-specific hooks (URL checks, live streams, body
// progress, browser logins, Options.ReadFile). Per-request fields are ignored.
func (r *Runner) SetTransport(in engine.Input) { r.transport = in }

// outputResults prints results in the requested format. For OutputJSON, the
// shape is conditional: a single result (the common case — one request with
// no expanded @depends chain) is printed as a single JSON object; multiple
// results (an expanded @depends chain and/or multiple -n names) are printed
// as a JSON array in the dependency-first execution order produced by
// RunSelected/requestchain.ResolveOrder, so the last requested request is
// the last array element. This mirrors the MCP run_request tool's
// object-vs-array contract (see internal/mcp/server.go's runRequestTool
// description and handleRunRequest) — both share cli.RunSelected as their
// execution/ordering source, so callers of either surface see the same
// shape rule.
func outputResults(results []ResponseResult, format OutputFormat) {
	if format != OutputBody {
		// Everything but the bare body (which is for piping into other tools)
		// shows the copy with secrets and private values removed.
		shown := make([]ResponseResult, len(results))
		for i, r := range results {
			shown[i] = r.forReport()
		}
		results = shown
	}
	switch format {
	case OutputQuiet:
		// No output
	case OutputBody:
		for i, r := range results {
			if i > 0 {
				fmt.Println("---")
			}
			if r.IsBinary && r.rawBody != nil {
				// Write raw bytes to stdout (pipe-friendly)
				os.Stdout.Write(r.rawBody)
			} else {
				fmt.Print(r.Body)
			}
		}
	case OutputJSON:
		var output interface{}
		if len(results) == 1 {
			output = results[0]
		} else {
			output = results
		}
		data, _ := json.MarshalIndent(output, "", "  ")
		fmt.Println(string(data))
	case OutputFull:
		fallthrough
	default:
		for i, r := range results {
			if i > 0 {
				fmt.Println("\n---")
			}
			if r.RequestName != "" {
				fmt.Printf("Request: %s\n", r.RequestName)
			}
			for _, warning := range r.Warnings {
				fmt.Printf("Note: %s\n", warning)
			}
			if r.Error != "" {
				fmt.Printf("Error: %s\n", r.Error)
				continue
			}
			if r.Skipped {
				fmt.Printf("%s %s\n", r.Method, r.URL)
				continue
			}
			fmt.Printf("%s %s\n", r.Method, r.URL)
			fmt.Printf("Status: %s\n", r.StatusText)
			fmt.Printf("Time: %dms, Size: %d bytes\n", r.ResponseTime, r.Size)
			printAssertions(r.Assertions)
			fmt.Println()
			if r.IsBinary {
				fmt.Printf("[Binary response: %s, %s]\n",
					r.ContentType,
					formatBinarySize(r.Size))
			} else if r.Body != "" {
				// Try to pretty print JSON
				var js interface{}
				if err := json.Unmarshal([]byte(r.Body), &js); err == nil {
					pretty, _ := json.MarshalIndent(js, "", "  ")
					fmt.Println(string(pretty))
				} else {
					fmt.Println(r.Body)
				}
			}
		}
	}
}

func printAssertions(assertions []sr.AssertionResult) {
	if len(assertions) == 0 {
		return
	}
	passed := 0
	for _, a := range assertions {
		if a.Passed {
			passed++
		}
	}
	fmt.Printf("Assertions: %d passed, %d failed\n", passed, len(assertions)-passed)
	for _, a := range assertions {
		mark := "PASS"
		if !a.Passed {
			mark = "FAIL"
		}
		if a.Stage != "" {
			fmt.Printf("  %s [%s] %s\n", mark, a.Stage, a.Message)
		} else {
			fmt.Printf("  %s %s\n", mark, a.Message)
		}
	}
}

func formatBinarySize(bytes int64) string {
	if bytes == 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB"}
	k := float64(1024)
	size := float64(bytes)
	i := 0
	for size >= k && i < len(units)-1 {
		size /= k
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", bytes)
	}
	return fmt.Sprintf("%.1f %s", size, units[i])
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen-3] + "..."
}

func prettyJSON(data []byte) string {
	var buf bytes.Buffer
	if err := json.Indent(&buf, data, "", "  "); err != nil {
		return string(data)
	}
	return buf.String()
}
