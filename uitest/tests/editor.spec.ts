import fs from 'node:fs';
import path from 'node:path';
import { workspace } from '../paths.mjs';
import { editor, expect, openFile, responsePanel, test, typeInEditor, useEnvironment } from './app';

test('the editor underlines what the parser cannot accept', async ({ app }) => {
  await openFile(app, 'basics');
  await typeInEditor(app, 'GTE {{baseUrl}}/echo\n');
  await expect(app.locator('.cm-lintRange-error').first()).toBeVisible();

  await typeInEditor(app, 'GET {{baseUrl}}/echo\n');
  // Says which text is still underlined if this fails.
  await expect.poll(() => app.locator('.cm-lintRange-error').allInnerTexts(), { timeout: 15_000 }).toEqual([]);
});

test('a request typed into the editor runs with the keyboard', async ({ app }) => {
  await openFile(app, 'basics');
  await useEnvironment(app, 'test');
  await typeInEditor(app, '@expect body.query.hello == world\nGET {{baseUrl}}/echo?hello=world\n');
  await app.keyboard.press('ControlOrMeta+Enter');
  await expect(responsePanel(app)).toContainText('200 OK');
  await expect(responsePanel(app).getByRole('tab', { name: /Tests/ })).toContainText('1/1');
});

test('saving writes the editor content to the file', async ({ app }) => {
  await openFile(app, 'contract');
  await typeInEditor(app, '# saved by the UI test\nGET {{baseUrl}}/total\n');
  await app.getByRole('button', { name: 'Save file' }).click();
  await expect.poll(() => fs.readFileSync(path.join(workspace, 'contract.http'), 'utf8')).toContain('saved by the UI test');
});

test('a file changed on disk is reloaded when there are no unsaved edits', async ({ app }) => {
  await openFile(app, 'contract');
  await expect(editor(app)).toContainText('@openapi');
  await app.waitForTimeout(2000); // the app checks watched files every 1.5 s
  fs.writeFileSync(path.join(workspace, 'contract.http'), '# changed outside the app\nGET {{baseUrl}}/total\n');
  await expect(editor(app)).toContainText('changed outside the app', { timeout: 15_000 });
});
