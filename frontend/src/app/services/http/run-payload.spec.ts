import type { FileTab } from '../../models/http.models';
import { buildRunPayload } from './run-payload';
import { isSuccessful, toResponseData, type RunStep } from './run-result';

const file = (overrides: Partial<FileTab> = {}): FileTab => ({
  id: 'f', name: 'a.http', content: '', groups: ['g'], responseData: {}, variables: {}, environments: {},
  requests: [{ method: 'GET', url: '/x', headers: {}, group: 'g', isMock: false, noHistory: true }], ...overrides,
});

describe('buildRunPayload', () => {
  it('sends only what the service needs', () => {
    const payload = buildRunPayload({ id: '1', file: file(), index: 0, currentEnv: '' });
    expect(payload.environment).toBe('default');
    expect(Object.keys(JSON.parse(JSON.stringify(payload.requests[0]))).sort()).toEqual(['headers', 'method', 'options', 'url']);
    expect(payload.requests[0]['url']).toBe('/x');
  });

  it('keeps WebSocket requests open for messages', () => {
    const ws = file({ requests: [{ method: 'WEBSOCKET', url: 'ws://h', headers: {} }] });
    expect(buildRunPayload({ id: '1', file: ws, index: 0, currentEnv: '', mockBaseUrl: 'http://m' })).toMatchObject({ live: true, requests: [{ url: 'ws://h' }] });
  });
});

describe('toResponseData', () => {
  const step: RunStep = { index: 0, method: 'GET', url: 'http://u', status: 200, statusText: 'OK', headers: null, body: 'b', responseTime: 3, size: 1 };

  it('shows the request as sent', () => {
    const response = toResponseData({ ...step, request: { method: 'POST', url: 'http://u?k=v', headers: { a: 'b' }, body: 'q' }, warnings: ['w'], redirects: [{ status: 302, url: 'http://old' }] });
    expect(response).toMatchObject({ headers: {}, processedUrl: 'http://u?k=v', warnings: ['w'], redirects: [{ status: 302, url: 'http://old' }] });
    expect(response.requestPreview).toMatchObject({ method: 'POST', body: 'q' });
  });

  it('keeps the received body when a script fails afterwards', () => {
    expect(toResponseData({ ...step, error: 'script failed' })).toMatchObject({ body: 'b', error: 'script failed', status: 200 });
  });

  it('judges success by status, errors and assertions', () => {
    expect(isSuccessful(toResponseData(step))).toBe(true);
    expect(isSuccessful(toResponseData({ ...step, status: 101 }))).toBe(true);
    expect(isSuccessful(toResponseData({ ...step, status: 101, error: 'x' }))).toBe(false);
    expect(isSuccessful(toResponseData({ ...step, status: 500 }))).toBe(false);
    expect(isSuccessful(toResponseData({ ...step, error: 'x' }))).toBe(false);
    expect(isSuccessful(toResponseData({ ...step, assertions: [{ passed: false, message: 'm' }] }))).toBe(false);
  });
});
