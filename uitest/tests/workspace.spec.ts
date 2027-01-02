import fs from 'node:fs';
import path from 'node:path';
import { workspace } from '../paths.mjs';
import { environment, expect, openFile, responsePanel, row, test, tree, useEnvironment } from './app';

test('a folder shows its request files and the requests inside them', async ({ app }) => {
  await expect(row(app, 'basics')).toBeVisible();
  await expect(row(app, 'login')).toBeVisible(); // in the auth subfolder
  await openFile(app, 'basics');
  await expect(row(app, 'get')).toBeVisible();
  await expect(row(app, 'post')).toBeVisible();
  await expect(app.getByRole('link', { name: /basics\.http/ })).toBeVisible();
});

test('environments come from the files around a request file', async ({ app }) => {
  await openFile(app, 'basics'); // has no @env lines of its own
  await expect(environment(app).locator('option')).toHaveText(['other', 'test']);
});

test('a request can be run from the sidebar', async ({ app }) => {
  await openFile(app, 'basics');
  await useEnvironment(app, 'test');
  await row(app, 'post').getByRole('button', { name: 'Run post', exact: true }).click();
  await expect(responsePanel(app)).toContainText('200 OK');
  await expect(responsePanel(app).getByRole('region', { name: 'Body' })).toContainText('"name": "Ada"');
});

test('the filter narrows the tree', async ({ app }) => {
  await app.getByRole('searchbox', { name: 'Filter files and requests' }).fill('cookie');
  await expect(row(app, 'cookies-redirects')).toBeVisible();
  await expect(row(app, 'basics')).toHaveCount(0);
});

test('files can be created, renamed, duplicated and deleted', async ({ app }) => {
  const file = (name: string) => path.join(workspace, name);

  await app.getByRole('button', { name: 'New file', exact: true }).click();
  await app.getByRole('textbox', { name: 'New file name' }).fill('scratch/first');
  await app.keyboard.press('Enter');
  await expect(row(app, 'first')).toBeVisible();
  expect(fs.existsSync(file('scratch/first.http'))).toBe(true);

  const menu = (label: string) => row(app, label).getByRole('button', { name: `More actions for ${label}` });

  await menu('first').click();
  await app.getByRole('menuitem', { name: 'Rename' }).click();
  await app.getByRole('textbox', { name: /name/i }).last().fill('second');
  await app.keyboard.press('Enter');
  await expect(row(app, 'second')).toBeVisible();
  expect(fs.existsSync(file('scratch/second.http'))).toBe(true);
  expect(fs.existsSync(file('scratch/first.http'))).toBe(false);

  await menu('second').click();
  await app.getByRole('menuitem', { name: 'Duplicate' }).click();
  await expect.poll(() => fs.readdirSync(file('scratch')).filter((f) => f.endsWith('.http')).length).toBe(2);

  await menu('second').click();
  await app.getByRole('menuitem', { name: /Delete|Trash/ }).click();
  const confirm = app.getByRole('button', { name: /^(Delete|Move to Trash)/ });
  if (await confirm.isVisible().catch(() => false)) await confirm.click();
  await expect.poll(() => fs.existsSync(file('scratch/second.http'))).toBe(false);
  await expect(row(app, 'second')).toHaveCount(0);
});

test('a file outside the folder cannot be reached through the sidebar', async ({ app }) => {
  // Every row belongs to the folder that was opened.
  const titles = await tree(app).locator('li.tree__row').evaluateAll((rows) => rows.map((r) => r.getAttribute('data-row') ?? ''));
  expect(titles.length).toBeGreaterThan(5);
  for (const id of titles) expect(id).not.toContain('..');
});
