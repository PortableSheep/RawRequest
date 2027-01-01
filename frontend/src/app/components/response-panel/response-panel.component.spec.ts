import { signal } from '@angular/core';
import { Subject } from 'rxjs';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/angular';
import { ResponsePanelComponent } from './response-panel.component';
import { WorkspaceStateService } from '../../services/workspace-state.service';
import { RequestExecutionService } from '../../services/request-execution.service';
import { HttpService } from '../../services/http.service';
import { ToastService } from '../../services/toast.service';
import { APP_BRIDGE } from '../../services/app-bridge.contract';
import type { ChainEntryPreview, ResponseData, ResponsePreview } from '../../models/http.models';

function entry(id: string, response: Partial<ResponsePreview> | null = {}, extra: Partial<ChainEntryPreview> = {}): ChainEntryPreview {
  return {
    id,
    label: id,
    request: { name: id, method: 'GET', url: `https://x.test/${id}`, headers: { 'X-Sent': 'yes' } },
    response: response && { status: 200, statusText: '200 OK', headers: { 'content-type': 'application/json' }, body: '{"name":"Ada"}', responseTime: 42, size: 14, ...response },
    ...extra,
  };
}

const run = (...chainItems: ChainEntryPreview[]): ResponseData => ({ ...(chainItems.at(-1)!.response as ResponseData), chainItems });

/** History entries for these runs, newest first, a minute apart. */
const storedRuns = (runs: ResponseData[]) =>
  runs.map((responseData, i) => ({ timestamp: new Date(Date.UTC(2026, 0, 1, 12, 30 - i)), method: 'GET', url: 'x', responseData }));

async function setup(options: { response?: ResponseData | null; history?: ResponseData; earlier?: ResponseData[]; loading?: boolean } = {}) {
  const fileFor = (response?: ResponseData | null) => ({ requests: [{ method: 'GET', url: 'x', headers: {} }], responseData: response ? { 0: response } : {}, activeRequestIndex: 0 });
  const file = signal<any>(fileFor(options.response));
  const reqExec = {
    isRequestRunningSignal: signal(options.loading ?? false),
    downloadProgressSignal: signal<{ downloaded: number; total: number } | null>(null),
    cancelActiveRequest: vi.fn().mockResolvedValue(undefined),
  };
  const http = { stream$: new Subject<any>(), sendMessage: vi.fn().mockResolvedValue(undefined) };
  const bridge = { saveBase64ToFile: vi.fn().mockResolvedValue('/tmp/x') };
  const toast = { success: vi.fn(), error: vi.fn() };
  const view = await render(ResponsePanelComponent, {
    providers: [
      { provide: WorkspaceStateService, useValue: { currentFileView: file, history: signal(options.earlier ? storedRuns(options.earlier) : options.history ? [{ responseData: options.history }] : []) } },
      { provide: RequestExecutionService, useValue: reqExec },
      { provide: HttpService, useValue: http },
      { provide: ToastService, useValue: toast },
      { provide: APP_BRIDGE, useValue: bridge },
    ],
  });
  const show = (response: ResponseData) => { file.set(fileFor(response)); view.fixture.detectChanges(); };
  return { ...view, reqExec, http, bridge, toast, show, tab: (name: RegExp) => fireEvent.click(screen.getByRole('tab', { name })) };
}

describe('ResponsePanelComponent', () => {
  let writeText: ReturnType<typeof vi.fn>;
  beforeEach(() => {
    Element.prototype.scrollTo ??= () => {}; // missing in jsdom
    writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
  });

  it('says how to start when nothing has run', async () => {
    await setup();
    expect(screen.getByText('Run a request to see its response here.')).toBeTruthy();
  });

  it('shows the body first, with status, time and size', async () => {
    const { container } = await setup({ response: run(entry('a')) });
    expect(screen.getByRole('tab', { selected: true }).textContent).toContain('Body');
    const head = container.querySelector('header')!.textContent;
    expect(head).toContain('200 OK');
    expect(head).toContain('42 ms');
    expect(head).toContain('14 B');
    expect(screen.queryByRole('list', { name: 'Requests in this run' })).toBeNull();
  });

  it('offers to add a secret that has no value', async () => {
    const { fixture } = await setup({ response: run(entry('a', { status: 0, statusText: '', error: 'Not sent: no value for {{secret:api_key}}' })) });
    fireEvent.click(screen.getByText('Add this secret'));
    expect(fixture.componentInstance.panels.showSecretsModal()).toBe(true);
    expect(fixture.componentInstance.panels.secretDraftKey()).toBe('api_key');
  });

  it('falls back to the latest history entry', async () => {
    const { container } = await setup({ history: run(entry('old', { status: 201, statusText: 'Created' })) });
    expect(container.querySelector('header')!.textContent).toContain('201 Created');
  });

  it('lists the steps of a chain and shows the chosen one', async () => {
    const { container, show } = await setup({ response: run(entry('login', { status: 201, statusText: 'Created' }), entry('profile')) });
    const steps = within(screen.getByRole('list', { name: 'Requests in this run' })).getAllByRole('button');
    expect(steps[1].getAttribute('aria-current')).toBe('true');
    fireEvent.click(steps[0]);
    expect(container.querySelector('header')!.textContent).toContain('201 Created');
    show(run(entry('login'), entry('profile', { status: 404, statusText: '404 Not Found' })));
    expect(container.querySelector('header')!.textContent).toContain('404 Not Found');
  });

  it('opens the tests when one failed, and keeps the chosen tab otherwise', async () => {
    const { show, tab } = await setup({ response: run(entry('a')) });
    tab(/Headers/);
    show(run(entry('a')));
    expect(screen.getByRole('tab', { selected: true }).textContent).toContain('Headers');
    show(run(entry('a', { assertions: [{ passed: true, message: 'ok' }, { passed: false, message: 'has a name' }] })));
    expect(screen.getByRole('tab', { selected: true }).textContent).toContain('1/2');
    expect(screen.getByText('has a name')).toBeTruthy();
    show(run(entry('a')));
    expect(screen.getByRole('tab', { selected: true }).textContent).toContain('Body');
  });

  it('moves between tabs with the arrow keys', async () => {
    await setup({ response: run(entry('a')) });
    fireEvent.keyDown(screen.getByRole('tablist'), { key: 'ArrowRight' });
    expect(screen.getByRole('tab', { selected: true }).textContent).toContain('Headers');
    fireEvent.keyDown(screen.getByRole('tablist'), { key: 'ArrowLeft' });
    fireEvent.keyDown(screen.getByRole('tablist'), { key: 'ArrowLeft' });
    expect(document.activeElement?.textContent).toContain('Request');
  });

  it('explains errors, warnings, skipped steps and redirects', async () => {
    const { tab } = await setup({
      response: run(entry('a', {
        status: 0, statusText: 'Request failed', error: 'connection refused', warnings: ['{{x}} is not defined'], timing: undefined,
        redirects: [{ status: 302, url: 'https://x.test/start' }],
      })),
    });
    expect(screen.getByRole('alert').textContent).toContain('connection refused');
    expect(screen.getByText('{{x}} is not defined')).toBeTruthy();
    tab(/Request/);
    expect(screen.getByText('302 https://x.test/start')).toBeTruthy();
    expect(screen.getByText('X-Sent')).toBeTruthy();
    tab(/Timing/);
    expect(screen.getByText('No timing was recorded.')).toBeTruthy();
  });

  it('filters JSON and copies what is shown', async () => {
    await setup({ response: run(entry('a', { body: '{"items":[{"id":1},{"id":2}]}' })) });
    const filter = screen.getByRole('textbox', { name: 'Filter JSON by path' });
    fireEvent.input(filter, { target: { value: 'items[*].id' } });
    fireEvent.click(screen.getByRole('button', { name: 'Copy' }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith('[\n  1,\n  2\n]'));
    fireEvent.input(filter, { target: { value: 'items[' } });
    expect(filter.getAttribute('aria-invalid')).toBe('true');
    fireEvent.input(filter, { target: { value: 'nope' } });
    expect(screen.getByText('Nothing in this response matches the filter.')).toBeTruthy();
  });

  it('counts search matches and steps through them', async () => {
    const { fixture } = await setup({ response: run(entry('a', { headers: {}, body: 'one\ntwo\nONE' })) });
    const box = screen.getByRole('searchbox', { name: 'Find in body' });
    fireEvent.input(box, { target: { value: 'one' } });
    fixture.detectChanges();
    expect(screen.getByRole('status').textContent).toBe('1 of 2');
    fireEvent.keyDown(box, { key: 'Enter' });
    expect(screen.getByRole('status').textContent).toBe('2 of 2');
    fireEvent.keyDown(box, { key: 'Enter' });
    expect(screen.getByRole('status').textContent).toBe('1 of 2');
  });

  it('previews images and isolates web pages', async () => {
    const { container, show } = await setup({ response: run(entry('a', { isBinary: true, contentType: 'image/png', body: 'QUJD' })) });
    expect(container.querySelector('img')!.getAttribute('src')).toBe('data:image/png;base64,QUJD');
    show(run(entry('a', { headers: { 'content-type': 'text/html' }, body: '<script>1</script>' })));
    expect(container.querySelector('iframe')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Preview' }));
    const frame = container.querySelector('iframe')!;
    expect(frame.getAttribute('sandbox')).toBe('');
    expect(frame.getAttribute('srcdoc')).toContain("default-src 'none'");
  });

  it('saves text and binary bodies, and ignores a cancelled dialog', async () => {
    const { bridge, show } = await setup({ response: run(entry('a', { body: 'é', headers: { 'content-type': 'text/plain' } })) });
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findByRole('button', { name: 'Saved' });
    expect(bridge.saveBase64ToFile).toHaveBeenCalledWith('w6k=', 'text/plain', 'https://x.test/a');
    show(run(entry('b', { isBinary: true, contentType: 'application/zip', body: 'QUJD' })));
    bridge.saveBase64ToFile.mockRejectedValue('save cancelled');
    fireEvent.click(screen.getByRole('button', { name: 'Saved' }));
    await screen.findByRole('button', { name: 'Save' });
    expect(bridge.saveBase64ToFile).toHaveBeenLastCalledWith('QUJD', 'application/zip', 'https://x.test/b');
  });

  it('copies the request as code and runs it again', async () => {
    const { fixture, toast } = await setup({ response: run(entry('a')) });
    const again = vi.fn();
    fixture.componentInstance.replayRequest.subscribe(again);
    fireEvent.change(screen.getByRole('combobox', { name: 'Copy request as code' }), { target: { value: 'curl' } });
    await waitFor(() => expect(toast.success).toHaveBeenCalled());
    expect(writeText.mock.calls[0][0]).toContain("curl 'https://x.test/a'");
    fireEvent.click(screen.getByRole('button', { name: 'Run again' }));
    expect(again).toHaveBeenCalledWith(expect.objectContaining({ id: 'a' }));
  });

  it('shows progress and can cancel while running', async () => {
    const { reqExec, fixture, container } = await setup({ response: run(entry('a')), loading: true });
    expect(container.querySelector('.response--stale')).toBeTruthy();
    reqExec.downloadProgressSignal.set({ downloaded: 1024, total: 2048 });
    fixture.detectChanges();
    expect(screen.getByText('Downloading: 1.0 KB of 2.0 KB')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(reqExec.cancelActiveRequest).toHaveBeenCalled();
  });

  it('has no message box for a stream that only sends', async () => {
    const { http, fixture } = await setup({ loading: true });
    http.stream$.next({ requestId: 'r1', kind: 'open', data: '200 OK', time: '2025-01-01T00:00:00Z' });
    fixture.detectChanges();
    expect(screen.getByRole('button', { name: 'Disconnect' })).toBeTruthy();
    expect(screen.queryByRole('textbox', { name: 'Message to send' })).toBeNull();
  });

  it('shows live messages and sends new ones', async () => {
    const { http, fixture } = await setup({ loading: true });
    http.stream$.next({ requestId: 'r1', kind: 'open', data: '', time: '2025-01-01T00:00:00Z', interactive: true });
    http.stream$.next({ requestId: 'r1', kind: 'in', data: 'hello', time: '2025-01-01T00:00:01Z' });
    fixture.detectChanges();
    expect(screen.getByText('hello')).toBeTruthy();
    const box = screen.getByRole('textbox', { name: 'Message to send' }) as HTMLTextAreaElement;
    box.value = 'hi';
    http.sendMessage.mockRejectedValueOnce(new Error('closed'));
    fireEvent.keyDown(box, { key: 'Enter' });
    expect((await screen.findByRole('alert')).textContent).toContain('closed');
    expect(box.value).toBe('hi');
    fireEvent.keyDown(box, { key: 'Enter' });
    await waitFor(() => expect(box.value).toBe(''));
    expect(http.sendMessage).toHaveBeenLastCalledWith('r1', 'hi');
    http.stream$.next({ requestId: 'r1', kind: 'close', data: '1000', time: '2025-01-01T00:00:02Z' });
    fixture.detectChanges();
    expect(screen.queryByRole('textbox', { name: 'Message to send' })).toBeNull();
  });

  describe('comparing with an earlier response', () => {
    const current = run(entry('users', { body: '{"name":"Ada","age":37}', responseTime: 42 }));
    const previous = run(entry('users', { body: '{"age":36,"name":"Ada"}', responseTime: 30 }));
    const older = run(entry('users', { status: 500, statusText: '500 Internal Server Error', body: 'oops', responseTime: 20 }));
    const compare = () => screen.getByRole('button', { name: 'Compare' }) as HTMLButtonElement;

    it('cannot compare when this request has no earlier response', async () => {
      await setup({ response: current, earlier: [current, run(entry('other'))] });
      expect(compare().disabled).toBe(true);
      expect(compare().title).toContain('run this request again');
    });

    it('shows what changed since the run before, in place of the tabs', async () => {
      await setup({ response: current, earlier: [current, previous, older] });
      expect(compare().disabled).toBe(false);
      expect(compare().getAttribute('aria-pressed')).toBe('false');
      fireEvent.click(compare());
      expect(compare().getAttribute('aria-pressed')).toBe('true');
      expect(screen.queryByRole('tablist')).toBeNull();
      const picker = screen.getByLabelText('Compare with') as HTMLSelectElement;
      expect(picker.options).toHaveLength(2); // The run on screen is not offered.
      expect(screen.getByText('1 line added, 1 removed.')).toBeTruthy();
      await waitFor(() => expect(document.activeElement).toBe(picker));
    });

    it('compares with an older run that is chosen', async () => {
      await setup({ response: current, earlier: [current, previous, older] });
      fireEvent.click(compare());
      const picker = screen.getByLabelText('Compare with') as HTMLSelectElement;
      fireEvent.change(picker, { target: { value: picker.options[1].value } });
      const diff = screen.getByRole('region', { name: 'Changes since an earlier response' });
      expect(within(diff).getByText('500 Internal Server Error')).toBeTruthy();
      expect(within(diff).getByText('4 lines added, 1 removed.')).toBeTruthy();
    });

    it('goes back to the response with Compare, Done or Escape, and returns focus', async () => {
      await setup({ response: current, earlier: [current, previous] });
      fireEvent.click(compare());
      fireEvent.click(compare());
      expect(screen.getByRole('tablist')).toBeTruthy();
      fireEvent.click(compare());
      fireEvent.click(screen.getByRole('button', { name: 'Done' }));
      expect(screen.getByRole('tablist')).toBeTruthy();
      fireEvent.click(compare());
      fireEvent.keyDown(screen.getByLabelText('Compare with'), { key: 'Escape' });
      expect(screen.getByRole('tablist')).toBeTruthy();
      await waitFor(() => expect(document.activeElement).toBe(compare()));
    });

    it('keeps comparing when the request runs again', async () => {
      const { show } = await setup({ response: previous, earlier: [previous, older] });
      fireEvent.click(compare());
      expect(screen.getByText('4 lines added, 1 removed.')).toBeTruthy();
      show(current); // History is not updated yet, so the newest stored run is now the one before.
      expect(screen.getByText('1 line added, 1 removed.')).toBeTruthy();
    });

    it('compares the chosen step of a chain with that step in earlier runs', async () => {
      const now = run(entry('login', { body: 'token-2', responseTime: 5 }), entry('users', { body: 'same', responseTime: 6 }));
      const before = run(entry('login', { body: 'token-1', responseTime: 3 }), entry('users', { body: 'same', responseTime: 4 }));
      await setup({ response: now, earlier: [now, before] });
      fireEvent.click(compare());
      expect(screen.getByText('The bodies are identical.')).toBeTruthy();
      fireEvent.click(within(screen.getByRole('list', { name: 'Requests in this run' })).getAllByRole('button')[0]);
      expect(screen.getByText('1 line added, 1 removed.')).toBeTruthy();
    });
  });
});
