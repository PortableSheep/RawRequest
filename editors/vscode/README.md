# RawRequest for VS Code

Write, lint and run `.http` / `.rest` files with the
[RawRequest](https://github.com/PortableSheep/RawRequest) command line, without
opening the desktop app.

## What you get

- **Syntax highlighting** for RawRequest files: `###` separators and titles,
  request lines, headers, `@directives`, `@var = value`, `@env.name.key`,
  `{{placeholders}}` (also `{{$uuid}}` and `{{secret:name}}`), comments, JSON
  bodies, and JavaScript in `< { }`, `> { }` and `{% %}` script blocks.
- **Run** above every request and **Run all** at the top of the file. `@mock`
  and `@mockinit` blocks are definitions, not requests, so they get no button.
- **Response view** beside the editor: status, time, size, headers, the body
  (JSON is formatted), test results, script logs and timing. When a request has
  `@depends`, every step of the chain is shown.
- **Environments**: pick one in the status bar. The list comes from
  `@env.<name>.` lines in the file, from `http-client.env.json`,
  `http-client.private.env.json` and `_env.http` in the file's folder and its
  parents up to the workspace folder, and from `rawrequest envs`.
- **Diagnostics** from `rawrequest lint` when a file is opened or saved.
- Outline and folding for requests.

## Requirements

The `rawrequest` binary must be installed:

```bash
# macOS
brew tap portablesheep/rawrequest https://github.com/portablesheep/homebrew-rawrequest
brew install --cask rawrequest

# macOS / Linux
curl -fsSL https://raw.githubusercontent.com/portablesheep/RawRequest/main/scripts/install.sh | bash
```

```powershell
# Windows
irm https://raw.githubusercontent.com/portablesheep/RawRequest/main/scripts/install.ps1 | iex
```

If it is not on your `PATH`, set `rawrequest.path` to its full path.

Running a single request needs a binary that has `rawrequest run --index`, and
diagnostics need one that has `rawrequest lint`. With an older binary, linting
is skipped without a message and running a single request reports that the
binary must be updated.

## Commands

| Command | Default key |
| :--- | :--- |
| RawRequest: Run Request at Cursor | <kbd>Ctrl/Cmd</kbd>+<kbd>Enter</kbd> |
| RawRequest: Run All Requests in File | <kbd>Ctrl/Cmd</kbd>+<kbd>Shift</kbd>+<kbd>Enter</kbd> |
| RawRequest: Select Environment | click the status bar item |
| RawRequest: Cancel Run | click the "running" status bar item |
| RawRequest: Lint File | |

## Settings

| Setting | Default | Use |
| :--- | :--- | :--- |
| `rawrequest.path` | `rawrequest` | The binary to run. |
| `rawrequest.defaultEnvironment` | empty | Environment used until you pick one. Empty leaves it to the CLI, which uses `default`. |
| `rawrequest.lint.enabled` | `true` | Lint on open and save. |
| `rawrequest.saveBeforeRun` | `true` | Save a modified file before running it. When off, the unsaved text is written to a hidden temporary file beside the original, run, and removed. |
| `rawrequest.timeoutSeconds` | `300` | Stop a run that takes longer. |

## How it runs requests

The extension only calls the binary; it sends nothing itself.

```
rawrequest run <file> --index <N> -e <environment> -o json   # one request and what it depends on
rawrequest run <file> -e <environment> -o json               # the whole file
rawrequest lint <file> --json
rawrequest envs <file>
rawrequest help                                              # to see whether lint exists
```

`N` is the position of the request in the file, counting mocks, as
`rawrequest list` prints it. Secrets are resolved by the binary, so
`{{secret:name}}` works as it does on the command line.

## Other `.http` extensions

If another extension also claims `.http` files (REST Client, for example), VS
Code picks one language for them. Choose **RawRequest HTTP** in the language
picker at the bottom right, or set it for good:

```json
"files.associations": { "*.http": "rawrequest-http", "*.rest": "rawrequest-http" }
```

## Development

```bash
npm install
npm run build     # bundles src/extension.ts to dist/extension.js
npm test          # type check, then unit tests
npm run package   # builds rawrequest-<version>.vsix
```

Open this folder in VS Code and press <kbd>F5</kbd> ("Run Extension") to try
it in a development host. To install the
packaged file: `code --install-extension rawrequest-0.1.0.vsix`.

The request locator in `src/locator.ts` follows the same rules as
`internal/cli/parser.go` and is tested against `testdata/http-corpus`. When the
grammar of the file format changes, change it there too.

## License

MIT
