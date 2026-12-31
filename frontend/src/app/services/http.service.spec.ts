import { Injector, inject, runInInjectionContext } from '@angular/core';
import { BACKEND_CLIENT, BackendClientContract } from './backend-client.contract';
import { ScriptConsoleService } from './script-console.service';
import { EventTransportService } from './event-transport.service';
import { HttpService, DownloadProgress } from './http.service';
import type { HistoryItem, LoadTestResults, FileTab } from '../models/http.models';

// ── Mocks ──────────────────────────────────────────────────────

function createBackendMock(): vi.Mocked<BackendClientContract> {
  return {
    run: vi.fn().mockResolvedValue({ steps: [], session: {} }),
    cancelRequest: vi.fn().mockResolvedValue(undefined),
    startLoadTest: vi.fn().mockResolvedValue(undefined),
    sendSessionMessage: vi.fn().mockResolvedValue(undefined),
    listCookies: vi.fn().mockResolvedValue([]),
    clearSession: vi.fn().mockResolvedValue(undefined),
    clearFileHistory: vi.fn().mockResolvedValue(undefined),
    loadFileHistoryFromDir: vi.fn().mockResolvedValue('[]'),
    loadFileHistoryFromRunLocation: vi.fn().mockResolvedValue('[]'),
    saveResponseFile: vi.fn().mockResolvedValue(''),
    saveResponseFileToRunLocation: vi.fn().mockResolvedValue(''),
    getScriptLogs: vi.fn().mockResolvedValue([]),
    clearScriptLogs: vi.fn().mockResolvedValue(undefined),
    recordScriptLog: vi.fn().mockResolvedValue(undefined),
    listSecrets: vi.fn().mockResolvedValue({}),
    saveSecret: vi.fn().mockResolvedValue({}),
    deleteSecret: vi.fn().mockResolvedValue({}),
    getSecretValue: vi.fn().mockResolvedValue(''),
    getVaultInfo: vi.fn().mockResolvedValue(null),
    hasMasterPassword: vi.fn().mockResolvedValue(false),
    setMasterPassword: vi.fn().mockResolvedValue(undefined),
    verifyMasterPassword: vi.fn().mockResolvedValue(false),
    resetVault: vi.fn().mockResolvedValue({}),
    exportSecrets: vi.fn().mockResolvedValue({}),
  };
}

function createScriptConsoleMock(): vi.Mocked<Pick<ScriptConsoleService, 'init' | 'record'>> {
  return {
    init: vi.fn().mockResolvedValue(undefined),
    record: vi.fn().mockResolvedValue(undefined),
  };
}

function createEventTransportMock(): { mock: vi.Mocked<Pick<EventTransportService, 'on'>>; triggerEvent: (event: string, data: any) => void } {
  const listeners = new Map<string, Set<(data: any) => void>>();
  const mock: vi.Mocked<Pick<EventTransportService, 'on'>> = {
    on: vi.fn().mockImplementation((event: string, callback: (data: any) => void) => {
      let set = listeners.get(event);
      if (!set) {
        set = new Set();
        listeners.set(event, set);
      }
      set.add(callback);
      return () => { set!.delete(callback); };
    }),
  };
  const triggerEvent = (event: string, data: any) => {
    listeners.get(event)?.forEach(cb => cb(data));
  };
  return { mock, triggerEvent };
}

function createService() {
  const backendMock = createBackendMock();
  const scriptConsoleMock = createScriptConsoleMock();
  const { mock: eventTransportMock, triggerEvent } = createEventTransportMock();

  const injector = Injector.create({
    providers: [
      HttpService,
      { provide: BACKEND_CLIENT, useValue: backendMock },
      { provide: ScriptConsoleService, useValue: scriptConsoleMock },
      { provide: EventTransportService, useValue: eventTransportMock },
    ],
  });

  const service = runInInjectionContext(injector, () => inject(HttpService));
  return { service, backendMock, scriptConsoleMock, eventTransportMock, triggerEvent };
}

// ── Tests ──────────────────────────────────────────────────────

describe('HttpService', () => {
  afterEach(() => {
    localStorage.clear();
  });

  describe('creation', () => {
    it('should create the service', () => {
      const { service } = createService();
      expect(service).toBeTruthy();
    });

    it('should initialise the script console on construction', () => {
      const { scriptConsoleMock } = createService();
      expect(scriptConsoleMock.init).toHaveBeenCalled();
    });

    it('should register a download-progress event listener on construction', () => {
      const { eventTransportMock } = createService();
      expect(eventTransportMock.on).toHaveBeenCalledWith('request:download-progress', expect.any(Function));
    });
  });

  describe('running requests', () => {
    const payload = { id: 'r', fileId: 'f', filePath: '/a.http', environment: 'dev', variables: {}, environments: {}, session: {}, requests: [], index: 0, live: false };

    it('passes runs, messages and session calls to the service', async () => {
      const { service, backendMock } = createService();
      await service.run(payload);
      expect(backendMock.run).toHaveBeenCalledWith(payload);
      await service.sendMessage('r', 'hello');
      expect(backendMock.sendSessionMessage).toHaveBeenCalledWith('r', 'hello');
      await service.clearSession({ id: 'f' });
      expect(backendMock.clearSession).toHaveBeenCalledWith('f', '');
    });

    it('runs load tests through events', async () => {
      const { service, backendMock, triggerEvent } = createService();
      const run = service.executeLoadTest(payload, { users: 2 });
      expect(backendMock.startLoadTest).toHaveBeenCalledWith({ ...payload, loadConfigJson: '{"users":2}' });
      triggerEvent('loadtest:done', { requestId: 'r', results: { totalRequests: 1 } });
      expect((await run).totalRequests).toBe(1);
    });

    it('cancels by id and reports failures', async () => {
      const { service, backendMock } = createService();
      await service.cancelRequest('');
      expect(backendMock.cancelRequest).not.toHaveBeenCalled();
      backendMock.cancelRequest.mockRejectedValue(new Error('gone'));
      await expect(service.cancelRequest('r')).rejects.toThrow('gone');
    });

    it('publishes stream messages', () => {
      const { service, triggerEvent } = createService();
      const seen: unknown[] = [];
      service.stream$.subscribe((m) => seen.push(m));
      triggerEvent('request:stream', { requestId: 'r', kind: 'in', data: 'x', time: '' });
      triggerEvent('request:stream', null);
      expect(seen).toHaveLength(1);
    });
  });

  describe('calculateLoadTestMetrics', () => {
    it('should compute metrics from load test results', () => {
      const { service } = createService();
      const results: LoadTestResults = {
        totalRequests: 100,
        successfulRequests: 95,
        failedRequests: 5,
        responseTimes: Array.from({ length: 100 }, (_, i) => (i + 1) * 10),
        errors: [],
        startTime: 0,
        endTime: 10000,
      };

      const metrics = service.calculateLoadTestMetrics(results);

      expect(metrics.totalRequests).toBe(100);
      expect(metrics.successfulRequests).toBe(95);
      expect(metrics.failedRequests).toBe(5);
      expect(metrics.requestsPerSecond).toBe(10); // 100 / 10s
      expect(metrics.averageResponseTime).toBeGreaterThan(0);
      expect(metrics.p50).toBeGreaterThan(0);
      expect(metrics.p95).toBeGreaterThan(0);
      expect(metrics.p99).toBeGreaterThan(0);
      expect(metrics.minResponseTime).toBe(10);
      expect(metrics.maxResponseTime).toBe(1000);
      expect(metrics.errorRate).toBeCloseTo(5, 2);
      expect(metrics.duration).toBe(10);
    });
  });

  // ── History management ───────────────────────────────────────

  describe('loadHistory', () => {
    it('should return parsed history items from the backend', async () => {
      const { service, backendMock } = createService();
      const now = new Date().toISOString();
      backendMock.loadFileHistoryFromRunLocation.mockResolvedValue(
        JSON.stringify([{ timestamp: now, method: 'GET', url: 'https://example.com', status: 200, statusText: 'OK', responseTime: 42, responseData: {} }])
      );

      const history = await service.loadHistory('file-1');

      expect(history).toHaveLength(1);
      expect(history[0].method).toBe('GET');
      expect(history[0].timestamp).toBeInstanceOf(Date);
    });

    it('should use loadFileHistoryFromDir when filePath is provided', async () => {
      const { service, backendMock } = createService();
      backendMock.loadFileHistoryFromDir.mockResolvedValue('[]');

      await service.loadHistory('file-1', '/path/to/file.http');

      expect(backendMock.loadFileHistoryFromDir).toHaveBeenCalled();
    });

    it('should return empty array for empty fileId', async () => {
      const { service } = createService();

      const history = await service.loadHistory('');

      expect(history).toEqual([]);
    });

    it('should return empty array on backend error', async () => {
      const { service, backendMock } = createService();
      backendMock.loadFileHistoryFromRunLocation.mockRejectedValue(new Error('disk error'));

      const history = await service.loadHistory('file-1');

      expect(history).toEqual([]);
    });
  });

  describe('addToHistory', () => {
    it('should save response file and reload history', async () => {
      const { service, backendMock } = createService();
      const item: HistoryItem = {
        timestamp: new Date(),
        method: 'POST',
        url: 'https://api.test',
        status: 201,
        statusText: 'Created',
        responseTime: 100,
        responseData: { status: 201, statusText: 'Created', headers: {}, body: '', responseTime: 100 },
      };
      backendMock.saveResponseFileToRunLocation.mockResolvedValue('/saved/path');
      backendMock.loadFileHistoryFromRunLocation.mockResolvedValue(JSON.stringify([item]));

      const result = await service.addToHistory('file-1', item);

      expect(backendMock.saveResponseFileToRunLocation).toHaveBeenCalled();
      expect(result).toHaveLength(1);
    });

    it('should skip history save when noHistory option is set', async () => {
      const { service, backendMock } = createService();
      backendMock.loadFileHistoryFromRunLocation.mockResolvedValue('[]');

      const item: HistoryItem = {
        timestamp: new Date(),
        method: 'GET',
        url: 'https://example.com',
        status: 200,
        statusText: 'OK',
        responseTime: 50,
        responseData: { status: 200, statusText: 'OK', headers: {}, body: '', responseTime: 50 },
      };

      await service.addToHistory('file-1', item, undefined, { noHistory: true });

      expect(backendMock.saveResponseFileToRunLocation).not.toHaveBeenCalled();
      expect(backendMock.saveResponseFile).not.toHaveBeenCalled();
    });

    it('should use saveResponseFile when filePath is provided', async () => {
      const { service, backendMock } = createService();
      backendMock.saveResponseFile.mockResolvedValue('/saved/path');
      backendMock.loadFileHistoryFromDir.mockResolvedValue('[]');

      const item: HistoryItem = {
        timestamp: new Date(),
        method: 'GET',
        url: 'https://example.com',
        status: 200,
        statusText: 'OK',
        responseTime: 50,
        responseData: { status: 200, statusText: 'OK', headers: {}, body: '', responseTime: 50 },
      };

      await service.addToHistory('file-1', item, '/path/to/file.http');

      expect(backendMock.saveResponseFile).toHaveBeenCalled();
    });
  });

  // ── File management ──────────────────────────────────────────

  describe('loadFiles / saveFiles', () => {
    it('should load files from localStorage', () => {
      const files: FileTab[] = [
        { id: 'f1', name: 'a.http', content: '', requests: [], environments: {}, variables: {}, responseData: {}, groups: [] },
      ];
      localStorage.setItem('rawrequest_files', JSON.stringify(files));

      const { service } = createService();
      const loaded = service.loadFiles();

      expect(loaded).toHaveLength(1);
      expect(loaded[0].id).toBe('f1');
    });

    it('should return empty array when nothing stored', () => {
      const { service } = createService();
      const loaded = service.loadFiles();

      expect(loaded).toEqual([]);
    });

    it('should save files to localStorage', () => {
      const { service } = createService();
      const files = [{ id: 'f1', name: 'b.http', content: 'GET /api', requests: [], environments: {}, variables: {}, responseData: {}, groups: [] }] as FileTab[];

      service.saveFiles(files);

      const stored = JSON.parse(localStorage.getItem('rawrequest_files') || '[]');
      expect(stored).toHaveLength(1);
      expect(stored[0].id).toBe('f1');
    });
  });

  // ── Download progress ────────────────────────────────────────

  describe('downloadProgress$', () => {
    it('should emit download progress events from the event transport', () => {
      const { service, triggerEvent } = createService();
      const events: DownloadProgress[] = [];
      service.downloadProgress$.subscribe(e => events.push(e));

      triggerEvent('request:download-progress', { requestId: 'dl-1', downloaded: 500, total: 1000 });

      expect(events).toHaveLength(1);
      expect(events[0]).toEqual({ requestId: 'dl-1', downloaded: 500, total: 1000 });
    });

    it('should default total to -1 when not provided', () => {
      const { service, triggerEvent } = createService();
      const events: DownloadProgress[] = [];
      service.downloadProgress$.subscribe(e => events.push(e));

      triggerEvent('request:download-progress', { requestId: 'dl-2', downloaded: 100 });

      expect(events[0].total).toBe(-1);
    });

    it('should default downloaded to 0 when not provided', () => {
      const { service, triggerEvent } = createService();
      const events: DownloadProgress[] = [];
      service.downloadProgress$.subscribe(e => events.push(e));

      triggerEvent('request:download-progress', { requestId: 'dl-3' });

      expect(events[0].downloaded).toBe(0);
    });

    it('should ignore events without a requestId', () => {
      const { service, triggerEvent } = createService();
      const events: DownloadProgress[] = [];
      service.downloadProgress$.subscribe(e => events.push(e));

      triggerEvent('request:download-progress', { downloaded: 100 });
      triggerEvent('request:download-progress', null);
      triggerEvent('request:download-progress', undefined);

      expect(events).toHaveLength(0);
    });
  });
});
