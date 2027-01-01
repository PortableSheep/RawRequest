package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"

	"rawrequest/internal/cli"
	"rawrequest/internal/engine"
	"rawrequest/internal/parsehttp"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// Options configures the MCP server.
type Options struct {
	DefaultEnv     string
	SecretResolver cli.SecretResolver
	Version        string
	Workspace      string
	// AllowHosts limits which hosts requests may reach. Empty allows any.
	AllowHosts []string
	// AllowSecretStores lets request files use {{secret:op://…}}, vault://
	// and aws-sm:// references. Off by default: the assistant runs files it
	// may have written itself.
	AllowSecretStores bool
}

// Serve creates and starts the MCP stdio server.
func Serve(opts Options) error {
	s := server.NewMCPServer(
		"RawRequest",
		opts.Version,
		server.WithToolCapabilities(false),
		server.WithResourceCapabilities(false, false),
		server.WithPromptCapabilities(false),
		server.WithInstructions("RawRequest is a code-first HTTP client. Use list_files to discover .http files in the workspace. Use list_requests to see available requests, then run_request to execute them. File paths are auto-resolved if only one .http file exists."),
		server.WithRecovery(),
	)

	workspace := opts.Workspace
	if workspace == "" {
		workspace = "."
	}

	h := &handlers{
		defaultEnv:     opts.DefaultEnv,
		secretResolver: opts.SecretResolver,
		version:        opts.Version,
		workspace:      workspace,
		allowHosts:     opts.AllowHosts,
		allowStores:    opts.AllowSecretStores,
		sessionVars:    make(map[string]string),
		scriptVars:     make(map[string]map[string]string),
		jar:            engine.NewCookieJar(),
	}

	// Tools
	s.AddTool(listFilesTool(), h.handleListFiles)
	s.AddTool(listRequestsTool(), h.handleListRequests)
	s.AddTool(runRequestTool(), h.handleRunRequest)
	s.AddTool(listEnvironmentsTool(), h.handleListEnvironments)
	s.AddTool(setVariableTool(), h.handleSetVariable)
	s.AddTool(createRequestTool(), h.handleCreateRequest)
	s.AddTool(updateRequestTool(), h.handleUpdateRequest)
	s.AddTool(saveVariableTool(), h.handleSaveVariable)

	// Resources
	s.AddResource(
		mcp.NewResource(
			"rawrequest://guide",
			"RawRequest Usage Guide",
			mcp.WithResourceDescription("How to use RawRequest MCP tools and .http file format"),
			mcp.WithMIMEType("text/markdown"),
		),
		h.handleGuideResource,
	)

	return server.ServeStdio(s)
}

type handlers struct {
	defaultEnv     string
	secretResolver cli.SecretResolver
	version        string
	workspace      string
	allowHosts     []string
	allowStores    bool

	mu          sync.Mutex // tool calls may arrive concurrently
	sessionVars map[string]string
	scriptVars  map[string]map[string]string // set by scripts, per .http file
	jar         *engine.CookieJar
}

// files limits file access to the workspace.
func (h *handlers) files() workspaceFiles { return workspaceFiles(h.workspace) }

// workspaceEnv reads the environment files between the workspace root and
// file, and nothing above the root.
func (h *handlers) workspaceEnv(file string) *cli.WorkspaceEnv {
	return cli.LoadWorkspaceEnv(file, h.workspace, h.files().ReadFile)
}

// checkURL enforces --allow-host.
func (h *handlers) checkURL(u *url.URL) error {
	if len(h.allowHosts) == 0 {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	for _, pattern := range h.allowHosts {
		pattern = strings.ToLower(pattern)
		if host == pattern || strings.HasPrefix(pattern, "*.") && strings.HasSuffix(host, pattern[1:]) {
			return nil
		}
	}
	return fmt.Errorf("host %s is not in this server's --allow-host list", u.Hostname())
}

// --- Tool definitions ---

func listFilesTool() mcp.Tool {
	return mcp.NewTool("list_files",
		mcp.WithDescription("Discover all .http files in the workspace. Returns file paths and request summaries for each file."),
	)
}

func listRequestsTool() mcp.Tool {
	return mcp.NewTool("list_requests",
		mcp.WithDescription("List all HTTP requests defined in a .http file. Returns name, method, URL, and group for each request."),
		mcp.WithString("file",
			mcp.Description("Path to the .http file. If omitted, auto-discovers files in workspace."),
		),
	)
}

func runRequestTool() mcp.Tool {
	return mcp.NewTool("run_request",
		mcp.WithDescription("Execute a named HTTP request from a .http file, including its full @depends chain. Returns the full response including status, headers, body, and timing. Response shape is conditional: if the request has no @depends chain (or the chain is already satisfied), returns a single JSON response object; if @depends expands the run into multiple steps, returns a JSON array of response objects ordered dependencies-first, with the requested request last."),
		mcp.WithString("file",
			mcp.Description("Path to the .http file. If omitted, auto-discovers files in workspace."),
		),
		mcp.WithString("name",
			mcp.Required(),
			mcp.Description("Name of the request to execute (from @name directive)"),
		),
		mcp.WithString("environment",
			mcp.Description("Environment to use (e.g. 'dev', 'staging'). Uses default if omitted."),
		),
	)
}

func listEnvironmentsTool() mcp.Tool {
	return mcp.NewTool("list_environments",
		mcp.WithDescription("List all environments and their variables defined in a .http file."),
		mcp.WithString("file",
			mcp.Description("Path to the .http file. If omitted, auto-discovers files in workspace."),
		),
	)
}

func setVariableTool() mcp.Tool {
	return mcp.NewTool("set_variable",
		mcp.WithDescription("Set a variable for use in subsequent request executions. Persists for the duration of this MCP session."),
		mcp.WithString("key",
			mcp.Required(),
			mcp.Description("Variable name"),
		),
		mcp.WithString("value",
			mcp.Required(),
			mcp.Description("Variable value"),
		),
	)
}

func createRequestTool() mcp.Tool {
	return mcp.NewTool("create_request",
		mcp.WithDescription("Create a new HTTP request in a .http file or update an existing one by name."),
		mcp.WithString("file",
			mcp.Description("Path to the .http file. If omitted, auto-discovers or defaults to 'requests.http'."),
		),
		mcp.WithString("name",
			mcp.Required(),
			mcp.Description("Request name (used for @name)"),
		),
		mcp.WithString("method",
			mcp.Required(),
			mcp.Description("HTTP method (e.g. GET, POST, PUT, DELETE)"),
		),
		mcp.WithString("url",
			mcp.Required(),
			mcp.Description("Target URL"),
		),
		mcp.WithObject("headers",
			mcp.Description("Optional key-value object of HTTP headers"),
		),
		mcp.WithString("body",
			mcp.Description("Optional raw request body content"),
		),
		mcp.WithString("preScript",
			mcp.Description("Optional JavaScript pre-request script"),
		),
		mcp.WithString("postScript",
			mcp.Description("Optional JavaScript post-request script"),
		),
		mcp.WithString("group",
			mcp.Description("Optional group name"),
		),
		mcp.WithString("depends",
			mcp.Description("Optional request name dependency"),
		),
		mcp.WithNumber("timeout",
			mcp.Description("Optional request execution timeout in seconds"),
		),
	)
}

func updateRequestTool() mcp.Tool {
	return mcp.NewTool("update_request",
		mcp.WithDescription("Modify an existing HTTP request in a .http file by name. Preserves developer comments and spacing."),
		mcp.WithString("file",
			mcp.Description("Path to the .http file. If omitted, auto-discovers."),
		),
		mcp.WithString("name",
			mcp.Required(),
			mcp.Description("The current name of the request to modify"),
		),
		mcp.WithString("newName",
			mcp.Description("New name for the request"),
		),
		mcp.WithString("method",
			mcp.Description("New HTTP method"),
		),
		mcp.WithString("url",
			mcp.Description("New URL"),
		),
		mcp.WithObject("headers",
			mcp.Description("New/updated key-value object of HTTP headers"),
		),
		mcp.WithString("body",
			mcp.Description("New request body content"),
		),
		mcp.WithString("preScript",
			mcp.Description("New JavaScript pre-request script"),
		),
		mcp.WithString("postScript",
			mcp.Description("New JavaScript post-request script"),
		),
		mcp.WithString("group",
			mcp.Description("New group name"),
		),
		mcp.WithString("depends",
			mcp.Description("New request name dependency"),
		),
		mcp.WithNumber("timeout",
			mcp.Description("New request execution timeout in seconds"),
		),
	)
}

func saveVariableTool() mcp.Tool {
	return mcp.NewTool("save_variable",
		mcp.WithDescription("Add or update a variable or environment variable in a .http file."),
		mcp.WithString("file",
			mcp.Description("Path to the .http file. If omitted, auto-discovers or defaults to 'requests.http'."),
		),
		mcp.WithString("key",
			mcp.Required(),
			mcp.Description("Variable name"),
		),
		mcp.WithString("value",
			mcp.Required(),
			mcp.Description("Variable value"),
		),
		mcp.WithString("environment",
			mcp.Description("Target environment name (e.g. dev, staging) to scope this variable. If omitted, sets a global variable."),
		),
	)
}

// --- Tool handlers ---

// resolveFile resolves the file parameter from a tool call.
// If file is provided, resolves it against workspace. If omitted, auto-discovers.
func (h *handlers) resolveFile(req mcp.CallToolRequest) (string, error) {
	file := req.GetString("file", "")
	if file != "" {
		return ResolveFilePath(h.workspace, file)
	}

	// Auto-discover
	files, err := DiscoverHttpFiles(h.workspace)
	if err != nil {
		return "", fmt.Errorf("error discovering files: %s", err)
	}
	if len(files) == 0 {
		return "", fmt.Errorf("no .http files found in workspace '%s'", h.workspace)
	}
	if len(files) > 1 {
		list := strings.Join(files, "\n  ")
		return "", fmt.Errorf("multiple .http files found. Specify 'file' parameter or use list_files tool:\n  %s", list)
	}
	return ResolveFilePath(h.workspace, files[0])
}

func (h *handlers) handleListFiles(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	files, err := DiscoverHttpFiles(h.workspace)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Error discovering files: %s", err)), nil
	}

	if len(files) == 0 {
		return mcp.NewToolResultText("No .http files found in workspace."), nil
	}

	type fileSummary struct {
		Path     string   `json:"path"`
		Requests int      `json:"requestCount"`
		Names    []string `json:"requestNames,omitempty"`
	}

	var summaries []fileSummary
	for _, f := range files {
		absPath, err := ResolveFilePath(h.workspace, f)
		if err != nil {
			continue
		}
		content, err := h.files().ReadFile(absPath)
		if err != nil {
			continue
		}
		parsed := cli.ParseHttpFile(string(content))
		reqs := parsed.ListRequests()

		var names []string
		for _, r := range reqs {
			if r.Name != "" && r.Name != "(unnamed)" {
				names = append(names, r.Name)
			}
		}

		summaries = append(summaries, fileSummary{
			Path:     f,
			Requests: len(reqs),
			Names:    names,
		})
	}

	data, _ := json.MarshalIndent(summaries, "", "  ")
	return mcp.NewToolResultText(string(data)), nil
}

func (h *handlers) handleListRequests(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	file, err := h.resolveFile(req)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	content, err := h.files().ReadFile(file)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Error reading file: %s", err)), nil
	}

	parsed := cli.ParseHttpFile(string(content))
	summaries := parsed.ListRequests()

	if len(summaries) == 0 {
		return mcp.NewToolResultText("No requests found in file."), nil
	}

	data, _ := json.MarshalIndent(summaries, "", "  ")
	return mcp.NewToolResultText(string(data)), nil
}

func (h *handlers) handleRunRequest(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	file, err := h.resolveFile(req)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	name, err := req.RequireString("name")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	env := req.GetString("environment", h.defaultEnv)
	if env == "" {
		env = "default"
	}

	content, err := h.files().ReadFile(file)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Error reading file: %s", err)), nil
	}

	parsed := cli.ParseHttpFile(string(content))
	requests := parsed.FindRequestsByName([]string{name})
	if len(requests) == 0 {
		return mcp.NewToolResultError(fmt.Sprintf("No request found with name '%s'", name)), nil
	}

	opts := &cli.Options{File: file, Variables: map[string]string{}, Environment: env, Timeout: 30}
	h.mu.Lock()
	for k, v := range h.sessionVars {
		opts.Variables[k] = v
	}
	runner := cli.NewRunner(opts, h.version)
	runner.RestoreScriptVariables(h.scriptVars[file])
	h.mu.Unlock()
	runner.SetContext(ctx)
	runner.LoadFile(parsed)
	runner.AllowSecretStores = h.allowStores
	runner.UseWorkspace(h.workspace, h.files().ReadFile)
	runner.SetTransport(engine.Input{
		CheckURL: h.checkURL,
		// Bodies, certificates and .proto files too: a request must not be a
		// way to send files from elsewhere on this computer.
		Options: engine.Options{ReadFile: h.files().ReadFile},
	})
	if h.jar != nil {
		runner.SetJar(h.jar)
	}
	if h.secretResolver != nil {
		runner.SetSecretResolver(h.secretResolver)
	}

	results, err := cli.RunSelected(parsed, runner, []string{name})
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Error resolving request chain: %s", err)), nil
	}
	for i := range results {
		results[i] = runner.RedactResult(results[i])
	}

	// Values captured by scripts stay with the file whose script set them.
	// Only this run's own assignments: another call may have changed or
	// replaced the rest while this one was running.
	h.mu.Lock()
	for key, value := range runner.AssignedVariables() {
		if h.scriptVars == nil {
			h.scriptVars = map[string]map[string]string{}
		}
		if h.scriptVars[file] == nil {
			h.scriptVars[file] = map[string]string{}
		}
		h.scriptVars[file][key] = value
	}
	h.mu.Unlock()

	// Keep the historical single-object JSON shape when the request has no
	// @depends chain (the common case), and only return an array when the
	// run actually expanded into multiple steps — so existing callers that
	// expect one object are unaffected. This conditional object-vs-array
	// contract is documented on the tool description above (see
	// runRequestTool); when an array is returned, cli.RunSelected/
	// rc.ResolveOrder guarantee dependency-first ordering, so the requested
	// request is always the last element.
	var output interface{}
	if len(results) == 1 {
		output = results[0]
	} else {
		output = results
	}

	data, _ := json.MarshalIndent(output, "", "  ")
	return mcp.NewToolResultText(string(data)), nil
}

func (h *handlers) handleListEnvironments(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	file, err := h.resolveFile(req)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	content, err := h.files().ReadFile(file)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Error reading file: %s", err)), nil
	}

	// Private values stay masked: the assistant needs the names, not the values.
	parsed := h.workspaceEnv(file).Masked().MergeInto(cli.ParseHttpFile(string(content)))
	envs := parsed.ListEnvironments()

	if len(envs) == 0 {
		return mcp.NewToolResultText("No environments defined in file."), nil
	}

	// Build a structured response
	type envInfo struct {
		Name      string            `json:"name"`
		Variables map[string]string `json:"variables"`
	}
	var result []envInfo
	for _, name := range envs {
		result = append(result, envInfo{
			Name:      name,
			Variables: parsed.Environments[name],
		})
	}

	data, _ := json.MarshalIndent(result, "", "  ")
	return mcp.NewToolResultText(string(data)), nil
}

func (h *handlers) handleSetVariable(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	key, err := req.RequireString("key")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	value, err := req.RequireString("value")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	h.mu.Lock()
	h.sessionVars[key] = value
	for _, vars := range h.scriptVars {
		delete(vars, key) // the newest assignment wins
	}
	h.mu.Unlock()
	return mcp.NewToolResultText(fmt.Sprintf("Variable '%s' set", key)), nil
}

func getArguments(req mcp.CallToolRequest) map[string]interface{} {
	if req.Params.Arguments == nil {
		return nil
	}
	if args, ok := req.Params.Arguments.(map[string]interface{}); ok {
		return args
	}
	if args, ok := req.Params.Arguments.(map[string]any); ok {
		res := make(map[string]interface{})
		for k, v := range args {
			res[k] = v
		}
		return res
	}
	return nil
}

func (h *handlers) handleCreateRequest(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	file, err := h.resolveFile(req)
	if err != nil {
		if strings.Contains(err.Error(), "no .http files found") {
			if file, err = ResolveFilePath(h.workspace, "requests.http"); err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
		} else {
			return mcp.NewToolResultError(err.Error()), nil
		}
	}

	name, err := req.RequireString("name")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	method, err := req.RequireString("method")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	url, err := req.RequireString("url")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	body := req.GetString("body", "")
	preScript := req.GetString("preScript", "")
	postScript := req.GetString("postScript", "")
	group := req.GetString("group", "")
	depends := req.GetString("depends", "")

	args := getArguments(req)

	var timeout int
	if args != nil {
		if timeoutArg, ok := args["timeout"]; ok && timeoutArg != nil {
			if f, ok := timeoutArg.(float64); ok {
				timeout = int(f)
			} else if i, ok := timeoutArg.(int); ok {
				timeout = i
			}
		}
	}

	var headers map[string]string
	if args != nil {
		if headersArg, ok := args["headers"]; ok && headersArg != nil {
			if hMap, ok := headersArg.(map[string]interface{}); ok {
				headers = make(map[string]string)
				for k, v := range hMap {
					headers[k] = fmt.Sprintf("%v", v)
				}
			} else if hMap, ok := headersArg.(map[string]any); ok {
				headers = make(map[string]string)
				for k, v := range hMap {
					headers[k] = fmt.Sprintf("%v", v)
				}
			}
		}
	}

	reqData := parsehttp.RequestData{
		Name:       name,
		Method:     method,
		URL:        url,
		Headers:    headers,
		Body:       body,
		PreScript:  preScript,
		PostScript: postScript,
		Group:      group,
		Depends:    depends,
		Timeout:    timeout * 1000,
	}

	err = parsehttp.WriteRequestToFile(h.files(), file, reqData)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to write request: %s", err)), nil
	}

	return mcp.NewToolResultText(fmt.Sprintf("Successfully created/updated request '%s' in %s", name, file)), nil
}

func (h *handlers) handleUpdateRequest(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	file, err := h.resolveFile(req)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	name, err := req.RequireString("name")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	newName := req.GetString("newName", "")
	method := req.GetString("method", "")
	url := req.GetString("url", "")
	body := req.GetString("body", "")
	preScript := req.GetString("preScript", "")
	postScript := req.GetString("postScript", "")
	group := req.GetString("group", "")
	depends := req.GetString("depends", "")

	args := getArguments(req)

	var timeout int
	if args != nil {
		if timeoutArg, ok := args["timeout"]; ok && timeoutArg != nil {
			if f, ok := timeoutArg.(float64); ok {
				timeout = int(f)
			} else if i, ok := timeoutArg.(int); ok {
				timeout = i
			}
		}
	}

	var headers map[string]string
	if args != nil {
		if headersArg, ok := args["headers"]; ok && headersArg != nil {
			if hMap, ok := headersArg.(map[string]interface{}); ok {
				headers = make(map[string]string)
				for k, v := range hMap {
					headers[k] = fmt.Sprintf("%v", v)
				}
			} else if hMap, ok := headersArg.(map[string]any); ok {
				headers = make(map[string]string)
				for k, v := range hMap {
					headers[k] = fmt.Sprintf("%v", v)
				}
			}
		}
	}

	reqData := parsehttp.RequestData{
		Name:       newName,
		Method:     method,
		URL:        url,
		Headers:    headers,
		Body:       body,
		PreScript:  preScript,
		PostScript: postScript,
		Group:      group,
		Depends:    depends,
		Timeout:    timeout * 1000,
	}

	err = parsehttp.UpdateRequestInFile(h.files(), file, name, reqData)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to update request: %s", err)), nil
	}

	return mcp.NewToolResultText(fmt.Sprintf("Successfully updated request '%s' in %s", name, file)), nil
}

func (h *handlers) handleSaveVariable(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	file, err := h.resolveFile(req)
	if err != nil {
		if strings.Contains(err.Error(), "no .http files found") {
			if file, err = ResolveFilePath(h.workspace, "requests.http"); err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
		} else {
			return mcp.NewToolResultError(err.Error()), nil
		}
	}

	key, err := req.RequireString("key")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	value, err := req.RequireString("value")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	environment := req.GetString("environment", "")

	err = parsehttp.SaveVariableInFile(h.files(), file, key, value, environment)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to save variable: %s", err)), nil
	}

	scope := "global"
	if environment != "" {
		scope = fmt.Sprintf("environment '%s'", environment)
	}
	return mcp.NewToolResultText(fmt.Sprintf("Successfully saved %s variable '%s' to %s", scope, key, file)), nil
}

// --- Resource handlers ---

func (h *handlers) handleGuideResource(_ context.Context, _ mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
	guide := strings.TrimSpace(`
# RawRequest MCP Usage Guide

## .http File Format

RawRequest uses .http files to define HTTP requests. Requests are separated by ` + "`###`" + `.

### Basic Request
` + "```" + `
### Login
@name login
POST {{baseUrl}}/auth/login
Content-Type: application/json

{"username": "{{user}}", "password": "{{secret:password}}"}

### Get Profile
@name getProfile
@depends login
GET {{baseUrl}}/profile
Authorization: Bearer {{login.response.body.token}}
` + "```" + `

## Directives
- ` + "`@name <name>`" + ` — Name the request (required for chaining and MCP execution)
- ` + "`@depends <name1>, <name2>`" + ` — Declare dependencies on other requests
- ` + "`@env.<envName>.<varName> = <value>`" + ` — Define environment-specific variables
- ` + "`@timeout <ms>`" + ` — Set request timeout
- ` + "`@auth bearer <token>`" + ` — Also: basic, apikey, digest, aws, oauth2
- ` + "`@no-redirect`, `@no-cookies`, `@insecure`, `@proxy <url>`" + ` — Transport settings
- ` + "`@group <name>`" + ` — Group related requests

## Variables
- ` + "`{{variableName}}`" + ` — Replaced with variable value
- ` + "`{{secret:keyName}}`" + ` — Replaced with secret from vault
- ` + "`{{env.SYSTEM_VAR}}`" + ` — System environment variable
- ` + "`{{<name>.response.body.<path>}}`" + ` — Value from an earlier response in the @depends chain, e.g. ` + "`{{login.response.body.items.0.id}}`" + `
- ` + "`{{<name>.response.headers.<header>}}`" + ` and ` + "`{{<name>.response.status}}`" + `
- ` + "`{{$uuid}}`, `{{$timestamp}}`, `{{$randomInt}}`" + ` — Generated values

A request is not sent while its URL, headers or credentials contain a variable with no value.

## Workflow
1. Use **list_files** to discover .http files in the workspace
2. Use **list_requests** to see available requests (file is auto-resolved if only one .http file exists)
3. Use **list_environments** to see available environments
4. Use **set_variable** to set any needed variables
5. Use **run_request** to execute requests
`)

	return []mcp.ResourceContents{
		mcp.TextResourceContents{
			URI:      "rawrequest://guide",
			MIMEType: "text/markdown",
			Text:     guide,
		},
	}, nil
}
