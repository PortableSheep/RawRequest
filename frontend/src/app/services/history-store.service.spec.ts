import { Injector, inject, runInInjectionContext } from '@angular/core';
import type { HistoryItem } from '../models/http.models';
import { HistoryStoreService } from './history-store.service';
import { HttpService } from './http.service';

describe('HistoryStoreService', () => {
  it('does not replace freshly saved history with an older in-flight load', async () => {
    let finishLoad!: (history: HistoryItem[]) => void;
    const httpMock = {
      loadHistory: vi.fn(() => new Promise<HistoryItem[]>(resolve => { finishLoad = resolve; }))
    };
    const injector = Injector.create({
      providers: [HistoryStoreService, { provide: HttpService, useValue: httpMock }]
    });
    const store = injector.get(HistoryStoreService);
    const pending = store.ensureLoaded('file');
    const saved: HistoryItem[] = [{
      timestamp: new Date(), method: 'GET', url: 'https://example.com', status: 200,
      statusText: 'OK', responseTime: 1,
      responseData: {
        status: 200, statusText: 'OK', headers: {}, body: 'x'.repeat(3 * 1024 * 1024), responseTime: 1
      }
    }];
    store.set('file', saved);
    finishLoad([]);

    expect(await pending).toBe(saved);
    expect(store.get('file')).toBe(saved);
  });

  it('loads once then serves from cache', async () => {
    const history: HistoryItem[] = [{
      id: 'h1',
      requestName: 'r',
      request: { method: 'GET', url: 'https://example.com', headers: {}, body: '' } as any,
      responseData: { status: 200, statusText: 'OK', headers: {}, body: 'ok', responseTime: 1 } as any,
      timestamp: new Date()
    } as any];

    const httpMock: Pick<HttpService, 'loadHistory'> = {
      loadHistory: vi.fn().mockResolvedValue(history)
    };

    const injector = Injector.create({
      providers: [
        HistoryStoreService,
        { provide: HttpService, useValue: httpMock }
      ]
    });

    const store = runInInjectionContext(injector, () => inject(HistoryStoreService));

    const first = await store.ensureLoaded('file1', '/tmp/file.http');
    const second = await store.ensureLoaded('file1', '/tmp/file.http');

    expect(first).toBe(history);
    expect(second).toBe(history);
    expect((httpMock.loadHistory as any)).toHaveBeenCalledTimes(1);
  });
});
