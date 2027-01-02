import { expect, openFile, responsePanel, row, runFile, steps, test, useEnvironment } from './app';

test('running a file shows every request and its checks', async ({ app }) => {
  await runFile(app, 'basics');
  await expect(steps(app)).toHaveCount(5);
  for (const step of await steps(app).all()) await expect(step).toContainText('200 OK');
  await steps(app).first().click();
  await expect(responsePanel(app).getByRole('tab', { name: /Tests/ })).toContainText('6/6');
});

test('skipped requests are shown as skipped, not failed', async ({ app }) => {
  await runFile(app, 'flow');
  await expect(steps(app)).toHaveCount(5);
  await expect(steps(app).nth(1)).toContainText('200 OK'); // polled until done
  await expect(steps(app).nth(2)).toContainText('Skipped');
  await expect(steps(app).nth(3)).toContainText('Skipped');
  await expect(steps(app).locator('.rr-status--error')).toHaveCount(0);
});

test('a dependency in another file runs first and is shown with its file', async ({ app }) => {
  await runFile(app, 'orders');
  await expect(steps(app)).toHaveCount(3);
  await expect(steps(app).first()).toContainText('login');
  await expect(steps(app).first()).toContainText('../auth/login.http');
  for (const step of await steps(app).all()) await expect(step).toContainText('200 OK');
});

test('a status the file expects is not shown as a failure', async ({ app }) => {
  await runFile(app, 'auth-schemes');
  await expect(steps(app)).toHaveCount(5);
  await expect(steps(app).last()).toContainText('401');
  await expect(steps(app).locator('.rr-status--error')).toHaveCount(0);
});

test('scripts, shared modules and cookies work as they do on the command line', async ({ app }) => {
  for (const file of ['scripts', 'cookies-redirects', 'bodies', 'variables', 'contract']) {
    await runFile(app, file);
    const panel = responsePanel(app);
    await expect(panel.getByRole('tab', { name: 'Body' })).toBeVisible();
    await expect(panel, `${file}.http failed to send`).not.toContainText(/Request failed/i);
    await expect(steps(app).locator('.rr-status--error'), `${file}.http has a failing request`).toHaveCount(0);
    // Every one of these files has checks; all of the shown request's must have run and passed.
    const tests = panel.getByRole('tab', { name: /Tests/ });
    await expect(tests, `${file}.http shows no checks`).toContainText(/\d+\/\d+/);
    const [passed, total] = (await tests.innerText()).match(/(\d+)\/(\d+)/)!.slice(1).map(Number);
    expect(total, `${file}.http ran no checks`).toBeGreaterThan(0);
    expect(passed, `${file}.http: checks of the shown request`).toBe(total);
  }
});

test('an unreachable server is reported, and a later run can succeed', async ({ app }) => {
  await openFile(app, 'basics');
  await useEnvironment(app, 'other'); // points at a port nothing listens on
  await app.getByRole('button', { name: 'Run all' }).click();
  await expect(steps(app).first()).toContainText(/failed/i);

  await useEnvironment(app, 'test');
  await app.getByRole('button', { name: 'Run all' }).click();
  await expect(steps(app).first()).toContainText('200 OK');
});

test('a response can be compared with the one before it', async ({ app }) => {
  await openFile(app, 'basics');
  await useEnvironment(app, 'test');
  const send = row(app, 'post').getByRole('button', { name: 'Run post', exact: true });
  await send.click();
  await expect(responsePanel(app)).toContainText('200 OK');
  await send.click();
  const compare = responsePanel(app).getByRole('button', { name: 'Compare' });
  await expect(compare).toBeEnabled();
  await compare.click();
  await expect(app.locator('app-response-diff, .diff, [class*=diff]').first()).toBeVisible();
});
