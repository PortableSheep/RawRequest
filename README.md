# RawRequest

**Code-first HTTP client platform.** Write requests in `.http` files. Run them from a polished desktop GUI, your terminal, or directly via your AI assistant.

![Main window](docs/MainWindow.png)

## Quick Install

**macOS (Homebrew):**
```bash
brew tap portablesheep/rawrequest https://github.com/portablesheep/homebrew-rawrequest
brew install --cask rawrequest
```

**macOS / Linux (curl):**
```bash
curl -fsSL https://raw.githubusercontent.com/portablesheep/RawRequest/main/scripts/install.sh | bash
```
On Linux (x86_64) this installs to `~/.local/bin` without sudo. The app needs
GTK 3 and WebKitGTK 4.1; the script tells you if they are missing.

**Debian / Ubuntu (.deb):** download `rawrequest_<version>_amd64.deb` from
[Releases](https://github.com/portablesheep/RawRequest/releases), then:
```bash
sudo apt install ./rawrequest_*_amd64.deb
```

**Windows (Scoop):**
```powershell
scoop install https://github.com/portablesheep/RawRequest/releases/latest/download/rawrequest.json
```

**Windows (PowerShell):**
```powershell
irm https://raw.githubusercontent.com/portablesheep/RawRequest/main/scripts/install.ps1 | iex
```

**Manual:** Download from [Releases](https://github.com/portablesheep/RawRequest/releases).

---

## One Engine, Three Modes

RawRequest compiled as a single Go binary operates in three distinct, seamless modes:

| Mode | Command / Environment | Purpose | Key Capabilities |
| :--- | :--- | :--- | :--- |
| **Desktop Mode** | **RawRequest Desktop (GUI)** | Visual workspace for building, debugging, and mock prototyping | Folder sidebar, response tests and timing, WebSocket sessions, encrypted secrets, load test charts |
| **CLI Mode** | `rawrequest run` / `lint` / `load` | CI/CD pipelines, shell scripting, and high-concurrency benchmarks | Whole folders, data files, JUnit and HTML reports, importers, ramp-up and failure thresholds |
| **MCP Mode** | `rawrequest mcp` | Direct stdio bridge for AI developer assistants (Claude, Copilot) | Limited to one folder (and, if you like, to certain hosts), run and edit requests |

---

## The `.http` File Syntax & Directives

RawRequest supports an enhanced version of the JetBrains/VS Code style `.http` format, incorporating stateful request chaining, concurrency configs, and JS-scripted API mocks in the same file.

```http
# === Environments ===
@env.dev.baseUrl = http://localhost:8080
@env.prod.baseUrl = https://api.example.com

# === Global Variables ===
@contentType = application/json

### GET Client Request
GET {{baseUrl}}/users
Accept: {{contentType}}

### Authenticate Outgoing Client Request
@name login
POST {{baseUrl}}/auth/login
Content-Type: {{contentType}}

< {
  // Pre-request JS script
  console.log('Initiating authenticating request...');
}

{
  "username": "admin",
  "password": "{{secret:adminPassword}}"
}

> {
  // Post-response JS assertions & variable sharing
  assert(response.status === 200, `Expected status 200 but got ${response.status}`);
  setVar('token', response.json.token);
}

### Chained Client Request (Requires Token)
@name getProfile
@depends login
GET {{baseUrl}}/profile
Authorization: Bearer {{token}}

### High-Concurrency Performance Benchmark
@name stressTest
@load duration=30s users=50 rampUp=5s rps=200

GET {{baseUrl}}/health
```

---

### More Than Plain HTTP

```http
### GraphQL: the body is the query; variables follow after a blank line
GRAPHQL {{baseUrl}}/graphql

query User($id: ID!) { user(id: $id) { name } }

{ "id": "1" }

### WebSocket: stays open in the app, so you can keep sending messages
WEBSOCKET wss://echo.example.com

### gRPC: uses server reflection, or a file named with @proto
GRPC grpc://localhost:50051/helloworld.Greeter/SayHello

{ "name": "Ada" }
```

| Directive | Use |
| :--- | :--- |
| `@auth basic <user> <password>` | Also `bearer <token>`, `digest`, `apikey <name> <value> [query]`, `oauth2 token_url=… client_id=…`, `aws access_key=… region=…` |
| `@timeout 5s` | Limit for this request |
| `@no-redirect`, `@no-cookies` | Do not follow redirects; ignore the cookie jar |
| `@proxy`, `@ca`, `@cert`, `@insecure` | Proxy, certificate authority, client certificate, skip TLS checks |
| `@no-history` | Never save this response to disk |

Generated values: `{{$uuid}}`, `{{$timestamp}}`, `{{$isoTimestamp}}`,
`{{$randomInt 1 100}}`, `{{$randomEmail}}` and more. Use earlier responses with
`{{login.response.body.token}}`.

**Which value wins:** values set at run time (`-V`, a data row, `setVar()`) come
first, then the active environment, then file globals. A request whose URL,
headers or directives still contain a placeholder without a value is not sent.

---

## Interactive Local Mock Server (with SQLite Backend)

RawRequest features a built-in stateful local Mock Server. You can mix mock definitions, startup initializers, and normal outgoing requests in the **exact same `.http` file**.

### Declaring Mocks & Startup Initializers
* **`@mockinit` Block:** Executed **exactly once** when the mock server starts up (before accepting HTTP calls). Use this to prepare your database tables and seed test data.
* **`@mock` Route Definition:** Preceded by `@mock` to define passive local endpoint responders. In the Desktop GUI, `@mock` definitions have **no play gutter buttons**, keeping your workspace uncluttered and cleanly dividing mock routes from active client triggers.

```http
### 1. Mock Database Initializer (Runs once at server boot)
@mockinit
< {
  // Initialize persistent SQLite database schema
  db.exec("CREATE TABLE IF NOT EXISTS users (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE, email TEXT)");
  
  // Seed database if empty
  const count = db.query("SELECT COUNT(*) as cnt FROM users")[0].cnt;
  if (count === 0) {
    db.exec("INSERT INTO users (name, email) VALUES ('Alice', 'alice@rawrequest.dev')");
  }
  console.log("Mock database schemas prepared successfully.");
}

### 2. Stateful Mock: Register a new profile into SQLite
@mock
POST /db/users
Content-Type: application/json

< {
  try {
    const body = JSON.parse(request.body);
    
    // Perform write query
    const res = db.exec("INSERT INTO users (name, email) VALUES (?, ?)", body.name, body.email);
    
    // Return dynamic stateful response
    response.status = 201;
    response.body = {
      id: res.lastInsertId,
      name: body.name,
      email: body.email,
      created: true
    };
  } catch(e) {
    response.status = 400;
    response.body = { error: "Failed to insert record: " + e.toString() };
  }
}

### 3. Stateful Mock: Query profiles from SQLite
@mock
GET /db/users
Content-Type: application/json

< {
  // Query records dynamically
  const users = db.query("SELECT * FROM users ORDER BY id DESC");
  response.body = users;
}
```

The mock server listens on `127.0.0.1` only. To reach it from other devices, run
`rawrequest mock api.http --host 0.0.0.0`.

### The Embedded SQLite JS Database API
Inside any `< { ... }` mock or initializer handler script, RawRequest exposes a dedicated persistent SQLite database via the global `db` object:

*   **`db.exec(sql, ...args)`**: Executes an action query (e.g. `CREATE`, `INSERT`, `UPDATE`, `DELETE`). Returns an object with:
    *   `rowsAffected`: Number of modified rows.
    *   `lastInsertId`: The auto-incremented primary ID of the inserted record.
*   **`db.query(sql, ...args)`**: Executes a read query (e.g. `SELECT`). Returns an array of objects representing the resulting rows.
*   **`db.get(sql, ...args)`**: Convenience method returning the first matched row object or `null`.

---

## Workspaces: Shared Environments and Folders

A folder of `.http` files is a workspace. Put values every file needs in one
place instead of repeating `@env` lines:

| File | What it holds | Commit it? |
| :--- | :--- | :--- |
| `http-client.env.json` | `{ "dev": { "baseUrl": "…" }, "$shared": { … } }` (the JetBrains format) | Yes |
| `http-client.private.env.json` | Same shape, for tokens and passwords. Values are masked in the app and removed from printed output and reports (`-o body` prints the response untouched) | No |
| `_env.http` | `@name = value` and `@env.dev.name = value` lines shared by the folder | Yes |
| `.env`, `.env.local` | `NAME=value` lines | No |

Files are read from the workspace root (the folder you opened, `--root`, or the
enclosing Git repository) down to the request file's folder; the nearest one
wins, and anything written in the request file itself wins over all of them.
`rawrequest envs api.http` shows the result and where it came from.

Requests can depend on requests in other files:

```http
### orders/list.http
@depends ../auth/login.http#login
GET {{baseUrl}}/orders
Authorization: Bearer {{login.response.body.token}}
```

## Checks, Retries and Flow

```http
@name job
# Up to 5 more tries, 2s apart, until the checks pass
@retry 5 2s
# Wait before sending
@delay 500ms
# Skipped, not failed, when this is false
@if {{stage}} != production
@expect status == 200
@expect body.state == done
@expect header Content-Type contains json
@expect time < 800
# The response must match the document
@openapi ./openapi.yaml
# Write the body to a file
@save ./out/job.json
GET {{baseUrl}}/jobs/{{start.response.body.id}}
```

`@expect` takes `== != < <= > >= contains matches exists` (and `not`) on
`status`, `time`, `size`, `header <Name>`, `body` and `body.path[0].field`.
`@skip` leaves a request out. `@save` only writes inside the request file's
folder or its workspace. Scripts can share code with
`require('./lib/sign.js')` and make a request of their own with
`sendRequest(url)` or `sendRequest({ method, url, headers, body })`.

## Secrets From Your Password Manager

```http
Authorization: Bearer {{secret:op://Engineering/api/token}}
X-Key: {{secret:vault://secret/data/api#key}}
X-Db:  {{secret:aws-sm://prod/db#password}}
X-Env: {{secret:env://API_TOKEN}}
X-File: {{secret:file://~/.config/api/token}}
```

These call the `op`, `vault` and `aws` tools you are already signed in to. The
value is used for the request and removed from output and reports.
`@auth ntlm <user> <password> [domain]` signs in to Windows-integrated services.

## CLI Mode

### `rawrequest run` — Execute Requests
Run client requests and verify APIs from your terminal:
```bash
# Run a specific named request
rawrequest run api.http -n login

# Target a specific environment profile
rawrequest run api.http -n getProfile -e prod

# Hydrate variables dynamically
rawrequest run api.http -n getProfile -V "baseUrl=https://api.custom.com"

# Stream only the JSON body response (perfect for jq piping)
rawrequest run api.http -n getProfile -o body | jq .
```

For test suites in CI, pass several files or a folder:
```bash
# Run every .http file in a folder and write reports (secrets are removed)
rawrequest run ./api -e staging --report-junit results.xml --report-html results.html

# Run once per row; the columns become variables
rawrequest run signup.http --data users.csv --bail
```
The exit code is 1 when a request or an assertion fails. When a request fails,
the requests that depend on it are skipped.

### `rawrequest lint` — Check Files Without Sending Anything
```bash
rawrequest lint api/                 # file:line:column: severity: message
rawrequest lint api/ --json --strict # for editors and CI; --strict fails on warnings
```
Reports unknown methods and directives, names used twice, `@depends` on
requests that do not exist or lead back to themselves, and variables nothing
defines.

### `rawrequest import` — Bring Your Collections
```bash
rawrequest import MyApi.postman_collection.json --dir ./api
```
Reads Postman, Insomnia and Bruno collections and OpenAPI documents, and turns
their scripts, auth and environments into `.http` files. In the app you can also
paste a cURL command into the editor.

Keep imported files current as the API changes:
```bash
rawrequest import openapi.yaml --dir api --sync --dry-run   # show what would change
rawrequest import openapi.yaml --dir api --sync             # add new operations, keep your edits
```

### `rawrequest load` — Stress Test APIs
Turn any request into a concurrency benchmark:
```bash
# Execute the @load configuration defined in the file
rawrequest load api.http -n healthCheck

# Override concurrent users and duration on the fly
rawrequest load api.http -n healthCheck --users 100 --duration 1m

# Define concurrent ramp-up, target rate, and failure abort threshold
rawrequest load api.http -n healthCheck --users 50 --rps 250 --ramp-up 10s --fail-rate 0.05
```

---

## Model Context Protocol (MCP) Server

Connect your AI assistants (Claude Code, Claude Desktop, GitHub Copilot) directly to your local APIs. RawRequest operates over a zero-port stdio transport.

### 1. Register the MCP Server
Add the following stdio configurations to your AI client's configuration file:

**Claude Desktop (`~/Library/Application Support/Claude/claude_desktop_config.json`):**
```json
{
  "mcpServers": {
    "rawrequest": {
      "command": "rawrequest",
      "args": ["mcp", "--workspace", "/absolute/path/to/project"]
    }
  }
}
```

**VS Code GitHub Copilot (`.vscode/mcp.json`):**
```json
{
  "servers": {
    "rawrequest": {
      "type": "stdio",
      "command": "rawrequest",
      "args": ["mcp", "--workspace", "${workspaceFolder}"]
    }
  }
}
```

Only `.http` files inside `--workspace` can be read or changed, and requests can
only send body, certificate and `.proto` files from there. Add
`--allow-host api.example.com` (repeatable) to limit where requests may go. It
covers redirects, token addresses and `@proxy`, but not a proxy set in the
environment that started the server. Password-manager references
(`{{secret:op://…}}`, `vault://`, `aws-sm://`) are refused unless you start the
server with `--allow-secret-stores`.

### 2. Available Stdio AI Tools
Once configured, the AI assistant can naturally invoke these tools:
*   `list_files`: Scans and discovers all `.http` files in the workspace.
*   `list_requests`: Lists request metadata inside a file (method, URL, parameters).
*   `run_request`: Executes a specific client request and returns the full body, status, headers, and timings.
*   `list_environments`: Discovers per-environment config profiles.
*   `set_variable`: Sets a temporary session variable context for request chains.
*   `create_request`: Creates a named request in a `.http` file.
*   `update_request`: Modifies an existing named request while preserving surrounding content.
*   `save_variable`: Persists a global or environment-scoped variable back to the `.http` file.

---

## Desktop Editor

*   **Folder Sidebar (<kbd>⌘ B</kbd>):** Open a folder and see every request in it. Filter, run or create files in place; right-click to rename, move, duplicate or delete (to the Trash), and see which files Git reports as changed.
*   **Problems as you type:** The editor underlines what the parser that runs your requests cannot accept, so the editor and `rawrequest lint` never disagree.
*   **Run All (<kbd>⌘ Shift ↵</kbd>):** Runs the file from top to bottom and opens the first step that failed.
*   **Response Panel:** Search and filter JSON (`items[*].name`), preview images and HTML, see tests and timing, compare a response with an earlier one from history, and copy a request as cURL and other languages.
*   **Console (<kbd>⌘ J</kbd>):** Script logs, mock traffic, and the variables and cookies of the current session.
*   **Mock Param Linter Bypass:** Dynamic path parameters (e.g. `/users/{{id}}` matching `{{id}}` inside the JSON mock body) are automatically analyzed as locally-scoped mock parameters. The linter suppresses "Unknown Variable" warning diagnostics for them, guaranteeing a completely clean, warning-free editor panel.
*   **Fuzzy Navigation Panels (with Mock Exclusions):** The Command Palette (<kbd>⌘ P</kbd>), which also finds files, environments and commands, and Outline Panel (<kbd>⌘ Shift O</kbd>) let you filter and jump across massive files in real-time. They automatically **exclude** `@mock` API definitions to prioritize standard outgoing client requests, while safely preserving execution indexes.
*   **Unsaved Changes Guard & Silent File watcher:** The GUI monitors open files' disk timestamps. If a file is modified externally (e.g. saved by an AI coding agent or IDE) and you have no unsaved changes in RawRequest, the editor **silently and instantly reloads** the new content. If you have dirty edits, a clear prompt guards your work.

---

## VS Code

[editors/vscode](editors/vscode) is an extension that adds syntax colouring,
a Run link above each request, an environment picker, problems from
`rawrequest lint`, and a response view. It is not on the Marketplace yet; build
it with `npm ci && npm run package` and install the `.vsix`.

---

## Development

See [CONTRIBUTING.md](CONTRIBUTING.md) for setup, dev workflow, and test
commands, and [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for the backend
and frontend architecture reference.

### Dev Workflow
```bash
# Setup Node dependencies
cd frontend && npm install && cd ..

# Launch development environment (hot-reloading Wails desktop + Go helper service)
./scripts/dev-build.sh
```

### Run the Tests
```bash
# Go unit tests plus the end-to-end suite (builds the binary and drives it
# against a local server; needs frontend/dist, so build the frontend once)
go test ./...

# Frontend
cd frontend && npm test

# VS Code extension
cd editors/vscode && npm ci && npm test
```

The end-to-end scenarios are plain `.http` files in [e2e/suite](e2e/suite):
everything under `pass/` must succeed and lint clean, everything under `fail/`
must fail with the text on its first line. Add a file to cover a new case.

The desktop app itself is tested by driving it: [uitest](uitest) starts the
real app and clicks through it with Playwright (`cd uitest && npm test`).

## License

MIT — see [LICENSE](./LICENSE). Free for personal and commercial use.
