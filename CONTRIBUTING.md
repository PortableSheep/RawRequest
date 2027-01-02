# Contributing

For the full architecture reference (project layout, backend/frontend
structure, entry points, generated code, and build requirements), see
[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

## Prerequisites
- Go 1.26.12+
- Node.js 20.19+
- Wails CLI: https://wails.io/docs/gettingstarted/installation

## Setup
```bash
cd frontend
npm ci
cd ..
```

## Run (dev)
```bash
wails dev
```

## Tests
Backend:
```bash
go test ./...
```

Frontend ([Vitest](https://vitest.dev)):
```bash
cd frontend
npm test             # single run (vitest run)
npm run test:watch   # watch mode (vitest)
```

Desktop UI ([Playwright](https://playwright.dev) against the real app; see
[uitest/README.md](uitest/README.md)):
```bash
cd uitest
npm install && npx playwright install chromium   # once
npm test
```

## Style
- Go is formatted via `gofmt`.
- Frontend code should keep unit-testable, deterministic logic in
  `*.logic.ts` modules with Vitest specs (`*.spec.ts`).

## Releasing
Pushing a branch named `release/1.2.3` runs
[.github/workflows/release.yml](.github/workflows/release.yml). It builds
macOS, Windows and Linux, and creates a **draft** release with:

| File | For |
| :--- | :--- |
| `RawRequest-v1.2.3-macos-universal.tar.gz` | Homebrew cask, `install.sh`, the in-app updater |
| `RawRequest-1.2.3-macos.dmg`, `RawRequest-1.2.3-macos.zip` | Manual install |
| `RawRequest-1.2.3-windows-portable.zip` | `install.ps1`, Scoop, the in-app updater |
| `RawRequest-1.2.3-windows-setup.exe` | Manual install, winget |
| `RawRequest-v1.2.3-linux-amd64.tar.gz` | `install.sh` on Linux |
| `rawrequest_1.2.3_amd64.deb` | Debian and Ubuntu |
| `rawrequest.json` | Scoop manifest (`scoop install <url of this file>`) |
| `winget-manifests-1.2.3.zip` | The three files winget needs |
| `SHA256SUMS.txt` | Checksums of all of the above |

After publishing the draft:

- **Scoop** works at once; the README's command installs from the latest
  release's `rawrequest.json`.
- **winget** needs a pull request to
  [microsoft/winget-pkgs](https://github.com/microsoft/winget-pkgs), which the
  workflow does not open. Unzip `winget-manifests-1.2.3.zip` into a fork of that
  repository (it already has the right folder structure), check it with
  `winget validate --manifest manifests/p/PortableSheep/RawRequest/1.2.3`, and
  open the pull request. The first submission is reviewed by a person; once it
  is accepted, add `winget install PortableSheep.RawRequest` to the README.
- **Windows signing** is built into the workflow and switches on once the
  signing secrets exist. [docs/WINDOWS_SIGNING.md](docs/WINDOWS_SIGNING.md)
  has the steps, and a test for the in-app update on Windows. Until then
  SmartScreen warns on first run.

The packaging scripts can be run by hand: `scripts/package_linux.sh <version>`
after a Linux `wails build -tags webkit2_41`, and
`scripts/package_manifests.sh <version> <folder with the Windows files>`.
