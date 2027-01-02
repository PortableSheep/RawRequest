// Starts what the UI tests need and keeps it running until this process is
// stopped: the test API, and the desktop app in development mode. In that
// mode the app is also reachable from a browser, with its real Go backend,
// which is what the tests drive.
//
//   node start.mjs        (Playwright runs this itself; see playwright.config.ts)
import { spawn, execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { apiUrl, appUrl, dialogs, home, repo, tmp } from './paths.mjs';
import { resetWorkspace } from './workspace.mjs';

const goEnv = (name) => execFileSync('go', ['env', name], { encoding: 'utf8' }).trim();

fs.rmSync(home, { recursive: true, force: true });
resetWorkspace();

// HOME moves so the app's settings, history and secrets are the test's own.
// The Go and npm caches stay where they are, or everything would rebuild.
const env = {
  ...process.env,
  HOME: home,
  USERPROFILE: home,
  // Go reads these before HOME for the settings folder, where secrets live.
  XDG_CONFIG_HOME: path.join(home, '.config'),
  XDG_CACHE_HOME: path.join(home, '.cache'),
  APPDATA: path.join(home, 'AppData', 'Roaming'),
  LOCALAPPDATA: path.join(home, 'AppData', 'Local'),
  // The system keychain is shared with a real install; keep the vault key in a file.
  RAWREQUEST_NO_KEYRING: '1',
  GOPATH: goEnv('GOPATH'),
  GOCACHE: goEnv('GOCACHE'),
  GOMODCACHE: goEnv('GOMODCACHE'),
  npm_config_cache: process.env.npm_config_cache ?? path.join(process.env.HOME ?? '', '.npm'),
  RAWREQUEST_TEST_DIALOGS: dialogs,
  // wails.json starts the front end with "ng"; use the project's own copy
  // rather than expecting one to be installed for the whole machine.
  PATH: [path.join(repo, 'frontend', 'node_modules', '.bin'), process.env.PATH].join(path.delimiter),
};

// "wails dev" rewrites this tracked file; it is put back when we stop.
const plist = path.join(repo, 'build', 'bin', 'rawrequest.app', 'Contents', 'Info.plist');
const plistBefore = fs.existsSync(plist) ? fs.readFileSync(plist) : null;

const children = [];
function run(name, command, args) {
  const log = fs.openSync(path.join(tmp, `${name}.log`), 'w');
  const child = spawn(command, args, { cwd: repo, env, stdio: ['ignore', log, log] });
  child.on('exit', (code) => {
    if (stopping) return;
    const file = path.join(tmp, `${name}.log`);
    console.error(`${name} exited (${code}); the end of ${file}:`);
    try {
      console.error(fs.readFileSync(file, 'utf8').split('\n').slice(-40).join('\n'));
    } catch { /* no log */ }
    stop(1);
  });
  children.push(child);
}
let stopping = false;
function stop(code = 0) {
  if (stopping) return;
  stopping = true;
  for (const child of children) {
    try { child.kill('SIGTERM'); } catch { /* already gone */ }
  }
  // The app that wails started is a grandchild. When this script leads its
  // process group (as it does under Playwright), end the whole group.
  try { process.kill(-process.pid, 'SIGTERM'); } catch { /* not the group leader */ }
  setTimeout(() => {
    if (plistBefore) fs.writeFileSync(plist, plistBefore);
    process.exit(code);
  }, 500);
}
process.on('SIGINT', () => stop());
process.on('SIGTERM', () => stop());

// Built first and run directly, so stopping it does not leave a child of "go run" behind.
const testapi = path.join(tmp, process.platform === 'win32' ? 'testapi.exe' : 'testapi');
execFileSync('go', ['build', '-o', testapi, './e2e/cmd/testapi'], { cwd: repo, stdio: 'inherit' });
run('testapi', testapi, ['-addr', new URL(apiUrl).host]);
// -nosyncgomod: an older wails on this machine must not rewrite go.mod.
run('app', 'wails', ['dev', '-nosyncgomod', '-devserver', new URL(appUrl).host, '-nocolour']);
console.log(`Starting the test API on ${apiUrl} and the app on ${appUrl} (first start takes a minute or two)`);
