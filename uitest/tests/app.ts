import { expect, test as base, type Page } from '@playwright/test';
import { workspace } from '../paths.mjs';
import { answerDialogs, resetWorkspace } from '../workspace.mjs';

/** A page with the app loaded, the workspace reset and its folder open. */
export const test = base.extend<{ app: Page }>({
  app: async ({ page }, use) => {
    resetWorkspace();
    await page.goto('/');
    await dismissUpdateNotice(page);
    await openFolder(page, workspace);
    await use(page);
  },
});
export { expect };

/** The "update available" card covers the bottom of the window. */
export async function dismissUpdateNotice(page: Page): Promise<void> {
  const later = page.getByRole('button', { name: 'Later' });
  try {
    await later.click({ timeout: 3000 });
  } catch {
    // No update notice this time.
  }
}

export async function openFolder(page: Page, folder: string): Promise<void> {
  answerDialogs({ openFolder: folder });
  const start = page.getByRole('button', { name: 'Open folder' });
  if (!(await start.isVisible().catch(() => false))) {
    await page.getByRole('button', { name: 'Files', exact: true }).click();
  }
  await start.click();
  await expect(tree(page)).toBeVisible();
}

export const tree = (page: Page) => page.getByRole('list', { name: 'Request files' });

/** A file or request row of the sidebar tree, by the text it shows (folders are left out). */
export const row = (page: Page, label: string) =>
  tree(page).locator('li.tree__row').filter({
    has: page.locator('.tree__label:not(.tree__label--folder)', { hasText: new RegExp(`^${escape(label)}$`) }),
  });

export async function openFile(page: Page, name: string): Promise<void> {
  await row(page, name).locator('.tree__main').click();
}

function escape(text: string): string {
  return text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

export const environment = (page: Page) => page.getByRole('combobox', { name: 'Environment' });

/** Picks an environment, once the app has loaded the ones from the environment files. */
export async function useEnvironment(page: Page, name: string): Promise<void> {
  await expect(async () => {
    await environment(page).selectOption(name, { timeout: 2000 });
    await page.waitForTimeout(300); // a late reload of the environment files may still land
    await expect(environment(page)).toHaveValue(name, { timeout: 1000 });
  }).toPass({ timeout: 15_000 });
}

export const responsePanel = (page: Page) => page.locator('app-response-panel');
/** The list of requests that ran, when more than one did. */
export const steps = (page: Page) => page.getByRole('list', { name: 'Requests in this run' }).getByRole('button');

/** Opens a file from the sidebar, selects the test environment and runs every request in it. */
export async function runFile(page: Page, file: string, env = 'test'): Promise<void> {
  await openFile(page, file);
  await useEnvironment(page, env);
  await page.getByRole('button', { name: 'Run all' }).click();
}

export const editor = (page: Page) => page.locator('.cm-content');

/** The editor's text, line by line. */
export async function editorText(page: Page): Promise<string> {
  return (await editor(page).locator('.cm-line').allInnerTexts()).map((l) => l.replace(/\n$/, '')).join('\n');
}

/**
 * Replaces what is in the editor, and makes sure that is what happened: a
 * notice that takes the keyboard for a moment would otherwise leave the old
 * text in place and the test looking at something else.
 */
export async function typeInEditor(page: Page, text: string): Promise<void> {
  await expect(async () => {
    await editor(page).click();
    await page.keyboard.press('ControlOrMeta+a');
    await page.keyboard.press('Delete');
    await page.keyboard.insertText(text);
    expect(await editorText(page)).toBe(text);
  }).toPass({ timeout: 20_000 });
}
