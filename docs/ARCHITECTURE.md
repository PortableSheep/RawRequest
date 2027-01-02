# Architecture

This is the canonical architecture reference for RawRequest. It is linked from
[README.md](../README.md) and [CONTRIBUTING.md](../CONTRIBUTING.md) — update
this file when the architecture changes rather than duplicating notes
elsewhere.

## Project Overview

RawRequest is a code-first HTTP client platform consisting of a Go backend and
an Angular frontend, compiled into a **single Go binary** that operates in
three modes:

1. **Desktop Mode (Wails):** A desktop GUI built with Angular, rendered by a
   native Wails v2 webview.
2. **CLI Mode:** Command-line tools for running requests (`rawrequest run`),
   load tests (`rawrequest load`), mock servers and imports.
3. **MCP Mode:** An MCP (Model Context Protocol) stdio server (`rawrequest
   mcp`) for integration with AI assistants.

### Key Technologies

* **Backend:** Go (1.26+), Wails v2, Goja (JavaScript execution), mcp-go.
* **Frontend:** Angular (v21+), CodeMirror 6, Vitest.
* **Data Format:** Enhanced `.http` files (JetBrains/VS Code style with
  RawRequest-specific extensions — see [README.md](../README.md) for syntax).

## Entry Points

* **`main.go`** (repo root) is the actual Go program entry point. It:
  * Parses CLI args via `internal/cli`; if a CLI/MCP/service command is
    detected, it runs that path and exits without starting the GUI.
  * Otherwise falls through to GUI mode, constructing `app.NewApp(...)` and
    starting `wails.Run(...)`.
  * Embeds the built frontend via `//go:embed all:frontend/dist` and the
    bundled `examples/*` via a second `//go:embed`.
* **`internal/app/app.go`** defines the `App` struct — the actual Wails-bound
  application object (`Bind: []interface{}{a}` in `main.go`). This is where
  most backend business logic and Wails-callable methods live:
  * Running requests (`run.go`), by handing them to the shared runner
  * The workspace folder (`workspace.go`)
  * Secret vault integration (`SecretVault`)
  * Script logging via ring buffer (`scriptLogs`)
  * Request cancellation tracking (`requestCancels`)

  Do not confuse the two: `main.go` wires up the process (CLI dispatch, Wails
  bootstrap, asset embedding); `internal/app/app.go` is the frontend-facing
  application logic.

## Backend Structure (`internal/`)

* `engine`: Sends one request: HTTP, GraphQL, WebSocket and gRPC, with auth
  (`@auth`), cookies, redirects, TLS and proxy options, and streaming.
* `cli`: The `.http` parser (`parser.go`), the `Runner` that executes requests,
  scripts and chains, and the commands (`run`, `load`, `list`, `envs`,
  `import`, reports, ...). **Every mode runs requests through this `Runner`
  and `engine`** — desktop, CLI, MCP and load tests behave the same.
* `parsehttp`: Edits request blocks in place for the MCP `create_request` and
  `update_request` tools. It leaves lines it was not asked to change alone.
* `requestchain`: Orders requests by their `@depends` directives.
* `importers`: Converts Postman, Insomnia, Bruno and OpenAPI exports.
* `scriptruntime`, `scriptexec`, `scripthelpers`: Run JavaScript in the Goja
  VM. `scriptexec/prelude.js` adds the `pm`, `bru`, `test` and `expect`
  compatibility layer used by imported scripts.
* `templating`: Dynamic values (`{{$uuid}}`) and references to earlier
  responses (`{{login.response.body.token}}`).
* `httpclientlogic`: Core HTTP client logic with a timing breakdown (DNS,
  TCP, TLS, TTFB, content transfer).
* `loadtest`, `loadtestbridge`, `loadtestpayload`, `loadtestrunlogic`: Load
  testing engine with RPS limiting, adaptive spawn rates, and failure-rate
  monitoring.
* `secretvaultlogic`: Encrypted secret storage backed by the OS keyring.
* `mcp`: MCP server implementation exposing tools to AI assistants.
* `mockserver`: Local stateful mock server (with embedded SQLite) described in
  the [README.md](../README.md).

### Parsing: One Grammar, Two Implementations

The editor needs positions and results on every keystroke, so the grammar
exists twice: `internal/cli/parser.go` (which executes files) and
`frontend/src/app/services/parser/parse-http-file.ts`. Both must pass the files
in `testdata/http-corpus/`. When changing the grammar, change both, add a case
there, and rewrite the expected results with
`go test ./internal/cli -run Corpus -update`.

Run buttons, the outline and highlighting use `locateRequests()` from the same
TypeScript parser. Do not detect requests in any other way: requests are run by
their index, so a second opinion about where they start runs the wrong one.

### Request Flow

1. The frontend sends the `.http` text and the indexes to run
   (`run-payload.ts`) to the backend service.
2. `cli.ParseHttpFile` parses it, and `requestchain` puts dependencies first.
3. For each request, the `cli.Runner`:
   * skips it if a dependency failed, including by a failed assertion;
   * runs the pre-script, then resolves the placeholders;
   * refuses to send if a placeholder in the URL, a header or a directive has
     no value (an unresolved placeholder in the body only gives a warning);
   * sends it through `engine`, then runs the post-script.
4. Each finished step and stream message is emitted as an event, and the
   complete result is returned as JSON.

Variables resolve in this order: runtime values (`-V`, data rows, `setVar()`,
MCP `set_variable`), the active environment, then file globals. File and
environment values may contain further placeholders. Values from scripts,
responses and secrets are used literally, so a server cannot make RawRequest
expand a secret.

### Local Service

The desktop app starts `rawrequest service` as a child process. It listens on
loopback only and requires a per-process bearer token, a loopback `Host`, and
the app's own `Origin`, so web pages and other users cannot drive it.

## Frontend Structure (`frontend/`)

**Framework:** Angular 21 with standalone components (no NgModules).

**Key Patterns:**

* **Logic separation:** Unit-testable, deterministic logic lives in
  `*.logic.ts` files with Vitest specs (`*.spec.ts`), organized under
  `frontend/src/app/logic/` and alongside components/services by feature.
* **Components:** UI components in `*.component.ts` files orchestrate logic
  and interact with Wails bindings. Keep components under ~200 lines;
  extract distinct responsibilities into services or sub-components.
* **Service extraction:** When a component manages state or orchestrates
  complex behavior (layout, keyboard shortcuts, panel visibility, request
  execution), extract that logic into an `@Injectable` service with its own
  tests.
* **Workspace:** `features/workspace/` holds the folder sidebar. Its files come
  from `App.ListWorkspace`; open tabs replace the saved version of their file.
  Renaming, moving, duplicating and deleting go through
  `internal/app/workspace_files.go`, which refuses any path that is not inside
  the folder once symlinks are resolved, never replaces a file, and deletes by
  moving to the trash. The tab of a renamed or moved file follows it; the tab
  of a deleted file stays open without a path. Git markers come from
  `App.WorkspaceGitStatus`.
* **Response panel:** `components/response-panel/` shows one step of a run at a
  time (body, headers, tests, timing, request sent). `live-session.component`
  replaces it while a WebSocket or streaming response is open.
* **Shortcuts:** `logic/app/shortcut-catalog.ts` is the only place to add one.
  ⌘R is blocked on purpose, because it would reload the window.
* **Fonts** are bundled; the app loads nothing from the network at startup.
* **CodeMirror:** Used for `.http` file editing with custom syntax
  highlighting and linting (custom lezer grammars).

**Large responses and history:**

Full responses are saved in `.responses/` history files unless `@no-history`
is set. Tab autosaves retain only a bounded response cache (256,000 body
characters across tabs, including chain previews), so editing does not
repeatedly serialize multi-megabyte downloads into synchronous localStorage.
Responses omitted from that tab cache remain available in history.

The response viewer bypasses syntax highlighting above 500,000 characters
and splits long plain-text lines into virtual rows of at most 2,000
characters. Rows have a fixed height for CDK scrolling; continuation rows
do not repeat line numbers. Copy/save actions still use the full body.
History loads must not overwrite newer history published by a completed save.

**Wails Integration:**

* Frontend calls Go via `@wailsjs/go/app/App` bindings.
* Go emits events to the frontend via `runtime.EventsEmit(ctx, eventName,
  data)` (for example, script logs are emitted as `"script-log"` events).

### `frontend/wailsjs/` — Generated Bindings

`frontend/wailsjs/` (containing `go/app/App.{d.ts,js}`, `go/models.ts`, and
`runtime/`) is **generated by the Wails CLI** from the Go `App` struct's
exported methods. It is regenerated automatically by `wails dev` / `wails
build` and by `scripts/dev-build.sh` / `scripts/build.sh`. Never hand-edit or
manually commit changes to files under `frontend/wailsjs/` — if the bindings
look stale or wrong, regenerate them by running Wails rather than editing the
generated output.

### `frontend/dist/` — Build Output Required for Go Builds

`main.go` embeds the built frontend with `//go:embed all:frontend/dist`.
`frontend/dist/` is git-ignored build output, **not** checked into the repo.
This means:

* `go build .` / `go run .` / `wails build` will fail (or embed a stale/empty
  tree) unless `frontend/dist/` has been populated first — either by running
  the frontend build (`cd frontend && npm run build`) or via `wails build`,
  which builds the frontend before compiling the Go binary.
* CI's backend job does **not** build the real frontend before running `go
  test ./...` — it creates a placeholder `frontend/dist/index.html` just to
  satisfy the `//go:embed` pattern, since backend tests don't depend on the
  actual bundled assets.
* If you only need to run backend Go tests locally without a full frontend
  build, you can create the same kind of placeholder
  (`mkdir -p frontend/dist && echo ok > frontend/dist/index.html`); for a
  real desktop build, always run the actual frontend build first.

## Development Conventions

### Backend (Go)

* **Formatting:** `gofmt` (standard Go formatting).
* **Test files:** Co-located with code as `*_test.go`.
* **Logic packages:** Pure logic in `internal/*/logic.go` with corresponding
  `logic_test.go`.
* **Platform-specific code:** Use build tags (e.g., `notify_native_darwin.go`,
  `notify_native_stub.go`, `suppress_gui_darwin.go`, `suppress_gui_windows.go`,
  `suppress_gui_stub.go`).
* **Concurrency:** Use `sync.RWMutex` for shared state (e.g., in
  `internal/app/app.go`).

### Frontend (Angular)

* **Styling:** SCSS.
* **Testing:** [Vitest](https://vitest.dev) (not Karma/Jasmine or Jest). Test
  files are `*.spec.ts` alongside the code under test. See
  [frontend/README.md](../frontend/README.md) for commands.

### Testing Standards

* **Backend unit tests:** Every core logic package in `internal/` should have
  corresponding `_test.go` files.
* **Backend integration tests:** Found in `internal/app` and
  `internal/importers` for cross-component validation.
* **Frontend unit tests:** Deterministic logic in `*.logic.ts` is tested with
  Vitest; components are tested via Angular's testing utilities where user
  interaction matters more than internal logic.

## Key Conventions

### HTTP File Format

* Requests are separated by `###` (three or more `#`).
* Directives start with `@`: `@name`, `@depends`, `@timeout`, `@load`,
  `@env.<env>.<var>`. The full list is in
  [reference.html](reference.html).
* Environment variables: `@env.dev.baseUrl = https://api.dev.example.com`.
* Global variables: `@token = abc123`, or declared in scripts via
  `setVar('token', 'abc123')`.
* Template syntax: `{{variableName}}`, `{{secret:password}}`,
  `{{login.response.body.token}}`, `{{$uuid}}`.
* Pre-scripts: `< { /* JavaScript */ }` (runs before the request).
* Post-scripts: `> { /* JavaScript */ }` (runs after the request, has access
  to `response`).

### Script Execution Context

Scripts have access to:

* `request`: Current request object with `{ method, url, headers, body,
  name, ... }`.
* `response`: Response object with `{ status, statusText, headers, body,
  json, ... }`.
* `setVar(key, value)`: Set a variable for use in subsequent requests.
* `assert(condition, message)`: Records a pass/fail result (shown in the
  response panel's Assertions section and logged to the console) and returns
  the boolean. A failure skips requests that depend on this one, but does not
  stop the script, so later assertions and
  `setVar()` calls still run. An uncaught script error is recorded as a failed
  assertion. In the CLI, any failed assertion makes `rawrequest run` exit 1;
  results are included as `assertions` in JSON/MCP output.
* `console.log()`, `console.error()`: Log to the script log panel.
* `response.<requestName>`: Access the response from a named request earlier
  in the chain.

Variables set via `setVar()` do not need to be pre-declared with `@varName =`
directives.

### Secret Management

* Secrets are stored encrypted in the OS keyring (macOS Keychain, Windows
  Credential Manager, Linux Secret Service).
* Referenced in requests as `{{secret:keyName}}`.
* Managed via the UI or `SecretVault` Go code (`internal/secretvaultlogic`).
  In the Secrets modal, filter by environment (or show all), then reveal values
  with the master password to view, copy, or edit them. Renaming a key does not
  update references in `.http` files.
* Secrets can be **Global** (shared by every file) or **scoped to a single
  `.http` file**, so two files can each define `client_secret` with different
  values. File-scoped secrets live in the vault under a synthetic environment
  bucket `@file:<env>:<absPath>` (see `secretvaultlogic/scope.go` and the
  frontend mirror `services/secret-scope.logic.ts`). Lookup order is
  file+env → file+default → env → default, in the GUI, CLI, and MCP runner.
  File-scoped secrets whose file was deleted/renamed are reported as
  `orphanedFiles` in vault info and can be cleaned up from the Secrets modal.

### Request Chaining

* Use `@name` to identify requests.
* Use `@depends` to declare dependencies: `@depends login, getUser`.
* Dependent requests run sequentially, accessing prior responses via
  `{{<name>.response.body.<path>}}`, `.headers.<name>` or `.status`.
* Example: `Authorization: Bearer {{login.response.body.token}}`.

### Load Testing

* Triggered via the `@load` directive with config, e.g.:
  ```
  @load duration=60s users=100 rampUp=10s rps=500
  ```
* Results include percentile breakdowns, error rates, and timing histograms.

## Project Structure

* `main.go`: Real process entry point (CLI dispatch, Wails bootstrap, asset
  embedding). See [Entry Points](#entry-points).
* `cmd/`: Entry points for sidecar utilities (e.g., `rawrequest-updater`).
* `frontend/`: Angular source code, assets, and Wails JS bindings
  (`frontend/wailsjs/`, generated — see above).
* `internal/`: All backend logic (see [Backend Structure](#backend-structure-internal)).
* `scripts/`: Automation scripts for building, installing, and development
  (`build.sh`, `dev-build.sh`, `install.sh`,
  `install.ps1`, ...).
* `docs/`: This architecture doc plus the public docs site source
  (`docs/index.html`, `docs/reference.html`) published via GitHub Pages.
* `examples/`: Sample `.http` files embedded into the binary and shown in the
  app's examples picker.
