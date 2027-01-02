import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { tmp, workspace } from '../paths.mjs';
import { answerDialogs } from '../workspace.mjs';
import { editor, expect, openFile, responsePanel, runFile, test, typeInEditor, useEnvironment } from './app';

test('a run is kept in the history of its file', async ({ app }) => {
  await runFile(app, 'contract');
  await expect(responsePanel(app)).toContainText('200 OK');
  await app.getByRole('button', { name: 'History', exact: true }).click();
  await expect(app.getByRole('button', { name: /GET 200 .*\/pets\/1/ })).toBeVisible();
});

test('the command palette finds files and requests', async ({ app }) => {
  await app.keyboard.press('ControlOrMeta+p');
  const palette = app.getByRole('dialog', { name: 'Command palette' });
  await palette.getByRole('combobox', { name: 'Search' }).fill('cookies');
  await palette.getByRole('option', { name: /^cookies-redirects\.http File/ }).click();
  await expect(app.getByRole('link', { name: /cookies-redirects\.http/ })).toBeVisible();
  await expect(editor(app)).toContainText('GET');

  await useEnvironment(app, 'test');
  await app.keyboard.press('ControlOrMeta+p');
  await palette.getByRole('option', { name: /Run all requests in this file/ }).click();
  await expect(responsePanel(app)).toContainText(/\d{3} /);
});

test('Open loads the files the dialog returns', async ({ app }) => {
  const outside = path.join(tmp, 'outside');
  fs.mkdirSync(outside, { recursive: true });
  const file = path.join(outside, 'loose.http');
  fs.writeFileSync(file, '### A file outside the folder\nGET {{baseUrl}}/total\n');
  answerDialogs({ openFiles: [file] });
  await app.getByRole('button', { name: 'Open existing file' }).click();
  await expect(app.getByRole('link', { name: /loose\.http/ })).toBeVisible();
  await expect(editor(app)).toContainText('A file outside the folder');
});

test('Save As writes a new file where the dialog says', async ({ app }) => {
  await openFile(app, 'contract');
  await typeInEditor(app, '# a copy\nGET {{baseUrl}}/total\n');
  const target = path.join(workspace, 'copy-of-contract.http');
  answerDialogs({ save: target });
  await app.getByRole('button', { name: 'More save options' }).click();
  await app.getByRole('menuitem', { name: /Save As/ }).click();
  await expect.poll(() => fs.existsSync(target) && fs.readFileSync(target, 'utf8')).toContain('# a copy');
  // The original is untouched.
  expect(fs.readFileSync(path.join(workspace, 'contract.http'), 'utf8')).toContain('@openapi');
});

test('the theme can be switched', async ({ app }) => {
  const theme = () => app.evaluate(() => document.documentElement.getAttribute('data-theme') ?? document.documentElement.className);
  const before = await theme();
  await app.getByRole('button', { name: 'More actions', exact: true }).click();
  await app.getByRole('menuitem', { name: /Switch to (Dark|Light) Theme/ }).click();
  await expect.poll(theme).not.toBe(before);
});
