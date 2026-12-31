import { TestBed } from '@angular/core/testing';
import { ServiceBackendClientService } from './service-backend-client.service';
import { ServiceConnectionService } from './service-connection.service';
import { EventTransportService } from './event-transport.service';

describe('service connection', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('holds calls until the service is up, then authenticates them', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response('{"default":["k"]}'));
    vi.stubGlobal('fetch', fetchMock);
    const call = TestBed.inject(ServiceBackendClientService).listSecrets();
    await Promise.resolve();
    expect(fetchMock).not.toHaveBeenCalled();
    TestBed.inject(ServiceConnectionService).connect({ baseUrl: 'http://127.0.0.1:9/', token: 't' });
    expect(await call).toEqual({ default: ['k'] });
    expect(fetchMock.mock.calls[0][0]).toBe('http://127.0.0.1:9/v1/list-secrets');
    expect(fetchMock.mock.calls[0][1].headers.Authorization).toBe('Bearer t');
  });

  it('reports the service message, or that it is unreachable', async () => {
    TestBed.inject(ServiceConnectionService).connect({ baseUrl: 'http://x', token: 't' });
    const client = TestBed.inject(ServiceBackendClientService);
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('unresolved variable: host\n', { status: 400 })));
    await expect(client.clearScriptLogs()).rejects.toThrow(/^unresolved variable: host$/);
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('Failed to fetch')));
    await expect(client.clearScriptLogs()).rejects.toThrow('not responding');
  });

  it('opens one event stream and dispatches by event name', async () => {
    const sources: any[] = [];
    vi.stubGlobal('EventSource', class { onmessage: any; close = vi.fn(); constructor(public url: string) { sources.push(this); } });
    const events = TestBed.inject(EventTransportService);
    const seen: unknown[] = [];
    const stopA = events.on('a', (p) => seen.push(p));
    const stopB = events.on('b', () => seen.push('b'));
    TestBed.inject(ServiceConnectionService).connect({ baseUrl: 'http://x', token: 'a&b' });
    await new Promise((resolve) => setTimeout(resolve));
    expect(sources.map((s) => s.url)).toEqual(['http://x/v1/events?token=a%26b']);
    sources[0].onmessage({ data: '{"event":"a","payload":1}' });
    sources[0].onmessage({ data: 'garbage' });
    expect(seen).toEqual([1]);
    stopA();
    expect(sources[0].close).not.toHaveBeenCalled();
    stopB();
    expect(sources[0].close).toHaveBeenCalled();
  });
});
