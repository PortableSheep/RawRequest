import fs from 'node:fs';
import path from 'node:path';
import { apiUrl, dialogs, home, repo, workspace } from './paths.mjs';

/** Puts the workspace back to its starting state. Safe while the app runs. */
export function resetWorkspace() {
  fs.rmSync(workspace, { recursive: true, force: true });
  fs.mkdirSync(home, { recursive: true });
  fs.cpSync(path.join(repo, 'e2e', 'suite', 'pass'), workspace, { recursive: true });
  // A repository root, so the search for environment files stops here.
  fs.mkdirSync(path.join(workspace, '.git'), { recursive: true });
  fs.writeFileSync(path.join(workspace, '.git', 'HEAD'), 'ref: refs/heads/main\n');
  fs.writeFileSync(
    path.join(workspace, 'http-client.env.json'),
    JSON.stringify({ test: { baseUrl: apiUrl, override: 'the workspace loses', cliVar: 'from -V' }, other: { baseUrl: 'http://127.0.0.1:9' } }, null, 2),
  );
  fs.writeFileSync(
    path.join(workspace, 'http-client.private.env.json'),
    JSON.stringify({ test: { privateToken: 'private-token-123456' } }, null, 2),
  );
  fs.writeFileSync(path.join(workspace, '.env'), 'DOTENV_VALUE="from dotenv"\n');
  answerDialogs({});
}

/** What the next native dialog returns, e.g. { openFolder: '/path' }. */
export function answerDialogs(answers) {
  fs.mkdirSync(path.dirname(dialogs), { recursive: true });
  fs.writeFileSync(dialogs, JSON.stringify(answers));
}
