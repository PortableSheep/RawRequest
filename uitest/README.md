# Desktop UI tests

These tests drive the real app: the real Go backend, the real Angular front
end, real files on disk and a real HTTP server to send requests to. They
click what a person would click and check what a person would see.

```bash
cd uitest
npm install
npx playwright install chromium   # once
npm test
```

The first start takes a minute or two while the app builds. A RawRequest
window opens while the tests run; leave it alone. Nothing touches your own
settings, history or secrets: the app runs with its home folder pointed at
`uitest/.tmp/home`.

To iterate quickly, keep the app running in one terminal and run tests in
another:

```bash
npm run app            # terminal 1: leave running
npm test               # terminal 2: starts in seconds
npx playwright test -g "compare"   # one test
npm run test:headed    # watch the browser do it
npm run report         # open the last run's report, with traces of failures
```

## How it works

| Piece | What it is |
| :--- | :--- |
| `start.mjs` | Starts the test API and `wails dev`. In that mode the app is also served to a normal browser, with the same backend the window uses; that is what Playwright drives. |
| `e2e/cmd/testapi` | The HTTP API the requests go to (port 34116). The same one the command-line tests in `e2e/` use. |
| `.tmp/ws` | The folder the tests open: a fresh copy of `e2e/suite/pass` with environment files, made before every test. |
| `RAWREQUEST_TEST_DIALOGS` | Native file dialogs cannot be clicked from a test. When this variable names a JSON file, the app returns that file's answers instead of opening a dialog (`internal/app/test_dialogs.go`). `answerDialogs()` in `workspace.mjs` writes it. |
| `tests/app.ts` | Shared helpers: open the folder, open a file, pick an environment, run, find rows and steps. |

## Adding a test

Use the `app` fixture; it gives you a page with the workspace folder already
open.

```ts
import { expect, responsePanel, runFile, steps, test } from './app';

test('my file passes in the app', async ({ app }) => {
  await runFile(app, 'basics');           // opens basics.http, picks "test", runs all
  await expect(steps(app)).toHaveCount(5);
  await expect(responsePanel(app)).toContainText('200 OK');
});
```

A new `.http` file in `e2e/suite/pass` is run by the command-line tests
automatically and is available here by its name.

## What these tests cannot see

They run the front end in Chromium, not in the window's own web view
(WebKit on macOS and Linux, WebView2 on Windows). So they do not cover:

- the native window itself: menus, title bar, window size and position,
  drag and drop of files from the desktop;
- the real file dialogs (they are answered, not shown);
- rendering differences in WebKit;
- installing, updating and signing. See [docs/WINDOWS_SIGNING.md](../docs/WINDOWS_SIGNING.md)
  for the update test on Windows.
