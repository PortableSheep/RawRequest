import { loadFileTabsFromStorage, saveFileTabsToStorage } from './file-tabs-storage';
import type { FileTab, ResponseData } from '../../models/http.models';

describe('file-tabs-storage', () => {
  it('omits multi-MB responses before serialization without changing the live response', () => {
    const body = 'x'.repeat(3 * 1024 * 1024);
    const response: ResponseData = { status: 200, statusText: 'OK', headers: {}, body, responseTime: 1 };
    const serializeResponse = vi.fn(() => { throw new Error('Large response was serialized'); });
    Object.defineProperty(response, 'toJSON', { value: serializeResponse });
    const file: FileTab = {
      id: 'large', name: 'large.http', content: 'GET https://example.com', requests: [],
      environments: {}, variables: {}, responseData: { 0: response }, groups: []
    };
    const setItem = vi.fn();

    saveFileTabsToStorage('k', [file], { getItem: () => null, setItem });

    expect(serializeResponse).not.toHaveBeenCalled();
    expect(setItem).toHaveBeenCalledOnce();
    expect(JSON.parse(setItem.mock.calls[0][1])[0]).toMatchObject({
      content: file.content, responseData: {}
    });
    expect(file.responseData[0].body).toBe(body);
  });

  it('includes chain bodies in the cache budget while preserving small responses', () => {
    const small: ResponseData = { status: 200, statusText: 'OK', headers: {}, body: 'ok', responseTime: 1 };
    const chain: ResponseData = {
      ...small,
      chainItems: [{
        id: 'download', label: 'download', request: { method: 'GET', url: '/', headers: {} },
        response: { ...small, body: 'x'.repeat(300_000) }
      }]
    };
    const file: FileTab = {
      id: 'file', name: 'file', content: '', requests: [], environments: {}, variables: {},
      responseData: { 0: small, 1: chain }, groups: []
    };
    const setItem = vi.fn();
    saveFileTabsToStorage('k', [file], { getItem: () => null, setItem });
    expect(JSON.parse(setItem.mock.calls[0][1])[0].responseData).toEqual({ 0: small });
  });

  it('shares the response budget across tabs and includes the exact boundary', () => {
    const response: ResponseData = {
      status: 200, statusText: 'OK', headers: {}, body: 'x'.repeat(128_000), responseTime: 1
    };
    const file: FileTab = {
      id: 'file', name: 'file', content: '', requests: [], environments: {}, variables: {},
      responseData: { 0: response }, groups: []
    };
    const setItem = vi.fn();
    saveFileTabsToStorage('k', [file, { ...file, id: 'second' }, { ...file, id: 'third' }],
      { getItem: () => null, setItem });
    const saved = JSON.parse(setItem.mock.calls[0][1]);
    expect(saved[0].responseData[0].body).toBe(response.body);
    expect(saved[1].responseData[0].body).toBe(response.body);
    expect(saved[2].responseData).toEqual({});
  });

  it('never stores the responses of @no-history runs', () => {
    const response: ResponseData = { status: 200, statusText: 'OK', headers: {}, body: 'private', responseTime: 1 };
    const request = { method: 'GET', url: '/', headers: {} };
    const file: FileTab = {
      id: 'f', name: 'f', content: '', requests: [request, request, { ...request, noHistory: true }], environments: {}, variables: {},
      responseData: { 0: { ...response, body: 'public' }, 1: { ...response, noHistory: true }, 2: response }, groups: []
    };
    const setItem = vi.fn();
    saveFileTabsToStorage('k', [file], { getItem: () => null, setItem });
    expect(setItem.mock.calls[0][1]).not.toContain('private');
    expect(Object.keys(JSON.parse(setItem.mock.calls[0][1])[0].responseData)).toEqual(['0']);
    expect(file.responseData[1].body).toBe('private');
  });

  it('loads empty array when missing', () => {
    const storage = { getItem: () => null, setItem: () => {} };
    expect(loadFileTabsFromStorage('k', storage)).toEqual([]);
  });

  it('roundtrips via JSON', () => {
    let data: string | null = null;
    const storage = {
      getItem: () => data,
      setItem: (_k: string, v: string) => {
        data = v;
      }
    };

    saveFileTabsToStorage('k', [{ id: '1', name: 't', content: '', requests: [], environments: {}, variables: {}, responseData: {}, groups: [] } as any], storage);
    const loaded = loadFileTabsFromStorage('k', storage);
    expect(Array.isArray(loaded)).toBe(true);
    expect(loaded[0].id).toBe('1');
  });

  it('does not persist savedContent duplicates', () => {
    let data: string | null = null;
    const storage = {
      getItem: () => data,
      setItem: (_k: string, v: string) => {
        data = v;
      }
    };

    saveFileTabsToStorage(
      'k',
      [{
        id: '1',
        name: 't',
        content: 'GET https://example.com',
        savedContent: 'GET https://example.com',
        requests: [],
        environments: {},
        variables: {},
        responseData: {},
        groups: []
      } as any],
      storage
    );

    const payload = JSON.parse(data || '[]');
    expect(payload[0].savedContent).toBeUndefined();
  });

  it('retries with empty responseData when quota is exceeded', () => {
    let saved: string | null = null;
    let attempts = 0;
    const storage = {
      getItem: () => saved,
      setItem: (_k: string, v: string) => {
        attempts += 1;
        if (attempts === 1) {
          throw new DOMException('quota exceeded', 'QuotaExceededError');
        }
        saved = v;
      }
    };

    const warn = vi.fn();
    saveFileTabsToStorage(
      'k',
      [{
        id: '1',
        name: 't',
        content: '',
        requests: [],
        environments: {},
        variables: {},
        responseData: { 0: { body: 'very large' } },
        groups: []
      } as any],
      storage,
      { warn }
    );

    expect(attempts).toBe(2);
    expect(warn).toHaveBeenCalled();
    const payload = JSON.parse(saved || '[]');
    expect(payload[0].responseData).toEqual({});
  });

  it('swallows JSON parse errors and logs', () => {
    const storage = { getItem: () => '{bad', setItem: () => {} };
    const error = vi.fn();
    expect(loadFileTabsFromStorage('k', storage, { error })).toEqual([]);
    expect(error).toHaveBeenCalled();
  });
});
