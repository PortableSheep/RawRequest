import { TestBed } from '@angular/core/testing';
import { signal } from '@angular/core';
import { RequestManagerService } from './request-manager.service';
import { HttpService } from './http.service';
import { NotificationService } from './notification.service';
import { MockServerService } from './mock-server.service';
import { WorkspaceStateService } from './workspace-state.service';
import type { FileTab, Request, ResponseData } from '../models/http.models';
import type { RunStep } from './http/run-result';

const request = (overrides: Partial<Request> = {}): Request => ({
  method: 'GET', url: 'https://example.com/api', headers: {}, ...overrides,
});

const step = (overrides: Partial<RunStep> = {}): RunStep => ({
  index: 0, method: 'GET', url: 'https://example.com/api', status: 200, statusText: 'OK',
  headers: {}, body: '{"ok":true}', responseTime: 40, size: 11, ...overrides,
});

const fileTab = (overrides: Partial<FileTab> = {}): FileTab => ({
  id: 'f1', name: 'a.http', content: '', requests: [request({ name: 'api' })], environments: { dev: { host: 'h' } },
  variables: { v: '1' }, responseData: {}, groups: [], selectedEnv: 'dev', ...overrides,
});

describe('RequestManagerService', () => {
  let service: RequestManagerService;
  let files: ReturnType<typeof signal<FileTab[]>>;
  let http: any;
  let notify: any;
  let mock: ReturnType<typeof signal<{ running: boolean; port: number }>>;
  let ws: any;
  let executed: Array<{ requestIndex: number; response: ResponseData }>;

  function setup(file: FileTab, steps: RunStep[] = [step()], session: Record<string, string> = {}): void {
    TestBed.resetTestingModule();
    files = signal([file]);
    mock = signal({ running: false, port: 8080 });
    http = {
      run: vi.fn().mockResolvedValue({ steps, session }),
      executeLoadTest: vi.fn(),
      calculateLoadTestMetrics: vi.fn().mockReturnValue({ totalRequests: 100, averageResponseTime: 20 }),
      cancelRequest: vi.fn().mockResolvedValue(undefined),
      addToHistory: vi.fn().mockResolvedValue([]),
    };
    notify = { notifyRequestComplete: vi.fn(), notifyChainComplete: vi.fn(), notifyLoadTestComplete: vi.fn() };
    ws = {
      files, currentFileIndex: signal(0), currentEnv: signal('dev'),
      onFilesChange: vi.fn((next: FileTab[]) => files.set(next)),
      onHistoryUpdated: vi.fn(),
    };
    TestBed.configureTestingModule({
      providers: [
        { provide: HttpService, useValue: http },
        { provide: NotificationService, useValue: notify },
        { provide: MockServerService, useValue: { status: mock } },
        { provide: WorkspaceStateService, useValue: ws },
      ],
    });
    service = TestBed.inject(RequestManagerService);
    executed = [];
    service.requestExecuted.subscribe((event) => executed.push(event));
  }

  it('sends the file context and stores the response, session values and history', async () => {
    setup(fileTab({ sessionVariables: { old: 'x' } }), [step()], { old: 'x', token: 't' });
    await service.executeRequestByIndex(0, 'run-1');

    expect(http.run).toHaveBeenCalledWith(expect.objectContaining({
      id: 'run-1', fileId: 'f1', environment: 'dev', variables: { v: '1' },
      environments: { dev: { host: 'h' } }, session: { old: 'x' }, index: 0, live: false,
    }));
    const file = files()[0];
    expect(file.sessionVariables).toEqual({ old: 'x', token: 't' });
    expect(file.responseData[0]).toMatchObject({ status: 200, body: '{"ok":true}' });
    expect(file.responseData[0].chainItems).toHaveLength(1);
    expect(http.addToHistory).toHaveBeenCalledWith('f1', expect.objectContaining({ status: 200 }), undefined, { noHistory: false });
    expect(ws.onHistoryUpdated).toHaveBeenCalledWith({ fileId: 'f1', history: [] });
    expect(notify.notifyRequestComplete).toHaveBeenCalledWith('api', 200, 40);
    expect(executed).toEqual([{ requestIndex: 0, response: file.responseData[0] }]);
  });

  it('shows every step of a chain and marks the requested one', async () => {
    const requests = [request({ name: 'login', noHistory: true }), request({ name: 'me', depends: 'login' })];
    setup(fileTab({ requests }), [step(), step({ index: 1, status: 404, responseTime: 10 })]);
    await service.executeRequestByIndex(1);

    const response = files()[0].responseData[1];
    expect(response.status).toBe(404);
    expect(response.chainItems?.map((c) => [c.label, c.isPrimary])).toEqual([['login', false], ['me', true]]);
    expect(notify.notifyChainComplete).toHaveBeenCalledWith(2, 50, false);
    expect(http.addToHistory.mock.calls[0][3]).toEqual({ noHistory: true });
    expect(response.noHistory).toBe(true);
  });

  it('explains a skipped request', async () => {
    const requests = [request({ name: 'login' }), request({ name: 'me', depends: 'login' })];
    setup(fileTab({ requests }), [
      step({ status: 500 }),
      step({ index: 1, status: 0, statusText: '', body: '', skipped: true, error: 'skipped: login failed' }),
    ]);
    await service.executeRequestByIndex(1);
    expect(files()[0].responseData[1]).toMatchObject({ statusText: 'Skipped', skipped: true, body: 'skipped: login failed' });
  });

  it('completes relative URLs with the running mock server', async () => {
    setup(fileTab({ requests: [request({ url: '/users' })] }));
    mock.set({ running: true, port: 9090 });
    await service.executeRequestByIndex(0);
    expect(http.run.mock.calls[0][0].requests[0].url).toBe('http://localhost:9090/users');
  });

  it('explains relative URLs without a mock server instead of sending them', async () => {
    setup(fileTab({ requests: [request({ url: '/users' })] }));
    await service.executeRequestByIndex(0);
    expect(http.run).not.toHaveBeenCalled();
    expect(executed[0].response.statusText).toBe('Mock Server Offline');
    expect(files()[0].responseData[0].body).toContain("'/users'");
  });

  it('reports a lost service as a failed response', async () => {
    setup(fileTab());
    http.run.mockRejectedValue(new Error('service gone'));
    await service.executeRequestByIndex(0);
    expect(executed[0].response).toMatchObject({ status: 0, error: 'service gone' });
    expect(files()[0].responseData[0].error).toBe('service gone');
  });

  it('keeps cancelled runs out of history', async () => {
    setup(fileTab(), [step({ status: 0, cancelled: true, error: 'cancelled' })]);
    await service.executeRequestByIndex(0);
    expect(executed[0].response.cancelled).toBe(true);
    expect(http.addToHistory).not.toHaveBeenCalled();
  });

  it('runs one request at a time and cancels the active one', async () => {
    setup(fileTab());
    let finish!: (value: unknown) => void;
    http.run.mockReturnValue(new Promise((resolve) => (finish = resolve)));
    const first = service.executeRequestByIndex(0, 'run-1');
    await service.executeRequestByIndex(0, 'run-2');
    await service.cancelActiveRequest();
    expect(http.run).toHaveBeenCalledTimes(1);
    expect(http.cancelRequest).toHaveBeenCalledWith('run-1');
    finish({ steps: [step()], session: {} });
    await first;
    http.cancelRequest.mockClear();
    await service.cancelActiveRequest();
    expect(http.cancelRequest).not.toHaveBeenCalled();
  });

  it('ignores an unknown request index', async () => {
    setup(fileTab());
    await service.executeRequestByIndex(9);
    expect(http.run).not.toHaveBeenCalled();
  });

  describe('load tests', () => {
    const loadFile = () => fileTab({ requests: [request({ name: 'load', loadTest: { users: 5 } })] });

    it('reports metrics, progress and completion after history is saved', async () => {
      setup(loadFile());
      const progress: unknown[] = [];
      service.requestProgress.subscribe((p) => progress.push(p));
      http.executeLoadTest.mockImplementation(async (_payload: unknown, config: unknown, onProgress: (p: unknown) => void) => {
        expect(config).toEqual({ users: 5 });
        onProgress({ requestId: 'x', type: 'load' });
        return { startTime: 1000, endTime: 3000 };
      });
      http.addToHistory.mockImplementation(async () => {
        expect(executed).toHaveLength(0);
        return [];
      });
      await service.executeRequestByIndex(0);
      expect(progress).toHaveLength(1);
      expect(executed[0].response).toMatchObject({ statusText: 'Load Test Complete', loadTestMetrics: { totalRequests: 100 } });
      expect(notify.notifyLoadTestComplete).toHaveBeenCalledWith('load', 100, 2000, 20);
    });

    it('distinguishes cancelled tests from failures', async () => {
      setup(loadFile());
      http.executeLoadTest.mockResolvedValue({ startTime: 0, endTime: 1, cancelled: true });
      await service.executeRequestByIndex(0);
      expect(executed[0].response.statusText).toBe('Load Test Cancelled');
      http.executeLoadTest.mockRejectedValue(new Error('unresolved variable: host'));
      await service.executeRequestByIndex(0);
      expect(executed[1].response.error).toBe('unresolved variable: host');
    });
  });
});
