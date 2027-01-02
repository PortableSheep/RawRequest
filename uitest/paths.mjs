// Where the app under test keeps everything. Nothing here touches the real
// home folder: the app is started with HOME pointing at .tmp/home.
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));

export const repo = path.resolve(here, '..');
export const tmp = path.join(here, '.tmp');
export const home = path.join(tmp, 'home');
/** The folder the tests open in the app; a copy of e2e/suite/pass. */
export const workspace = path.join(tmp, 'ws');
/** Answers for the native file dialogs (see internal/app/test_dialogs.go). */
export const dialogs = path.join(tmp, 'dialogs.json');
export const appUrl = 'http://127.0.0.1:34115';
export const apiUrl = 'http://127.0.0.1:34116';
