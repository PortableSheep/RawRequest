import type { FileTab, LoadTestMetrics, ResponseData } from '../../models/http.models';
import {
  applyResponseDataForFileId,
  buildCancelledResponse,
  buildFailureResponse,
  buildHistoryItem,
  buildLoadTestSummaryResponse,
  buildRequestId,
  decideLoadTestStatusText,
  pruneSessionVariables
} from './request-manager.logic';

describe('request-manager.logic', () => {
  it('pruneSessionVariables drops only values whose definition was edited', () => {
    const file = (token: string, dev: string): FileTab => ({
      id: 'f', name: '', content: '', requests: [], responseData: {}, groups: [],
      variables: { token }, environments: { dev: { host: dev } }, sessionVariables: { token: 't', host: 'h', captured: 'c' }
    });
    expect(pruneSessionVariables(file('a', 'x'), file('a', 'x'))).toEqual({ token: 't', host: 'h', captured: 'c' });
    expect(pruneSessionVariables(file('a', 'x'), file('b', 'x'))).toEqual({ host: 'h', captured: 'c' });
    expect(pruneSessionVariables(file('a', 'x'), file('a', 'y'))).toEqual({ token: 't', captured: 'c' });
  });

  it('buildRequestId is stable with explicit nowMs', () => {
    expect(buildRequestId('fileA', 7, 123)).toBe('fileA-7-123');
  });

  describe('applyResponseDataForFileId', () => {
    const resp: ResponseData = { status: 200, statusText: 'OK', headers: {}, body: 'x', responseTime: 1 };
    const makeFile = (id: string): FileTab => ({
      id, name: id, content: '', requests: [], environments: {}, variables: {}, responseData: {}, groups: []
    });

    it('writes into the file matching the id, regardless of position', () => {
      const files = [makeFile('a'), makeFile('b')];
      const updated = applyResponseDataForFileId(files, 'b', 2, resp);
      expect(updated).not.toBe(files);
      expect(updated[1].responseData[2]).toEqual(resp);
      expect(updated[0].responseData[2]).toBeUndefined();
    });

    it('does not mutate the original file objects', () => {
      const files = [makeFile('a')];
      applyResponseDataForFileId(files, 'a', 0, resp);
      expect(files[0].responseData[0]).toBeUndefined();
    });

    it('is a no-op when the file was closed mid-run', () => {
      const files = [makeFile('a')];
      expect(applyResponseDataForFileId(files, 'gone', 0, resp)).toBe(files);
    });
  });

  it('buildHistoryItem prefers processedUrl over fallbackUrl', () => {
    const resp: ResponseData = {
      status: 201,
      statusText: 'Created',
      headers: {},
      body: 'ok',
      responseTime: 10,
      processedUrl: 'https://processed.example'
    };

    const item = buildHistoryItem({
      now: new Date('2020-01-01T00:00:00.000Z'),
      method: 'GET',
      fallbackUrl: 'https://fallback.example',
      response: resp
    });

    expect(item.url).toBe('https://processed.example');
    expect(item.status).toBe(201);
  });

  it('buildFailureResponse explains the error and names the request', () => {
    const resp = buildFailureResponse(new Error('boom'), { name: 'X', method: 'GET', url: 'https://req.example', headers: {} });
    expect(resp).toMatchObject({ status: 0, statusText: 'Request failed', body: 'boom', error: 'boom', processedUrl: 'https://req.example' });
    expect(resp.requestPreview?.name).toBe('X');
  });

  it('buildCancelledResponse matches expected shape', () => {
    const resp = buildCancelledResponse();
    expect(resp.status).toBe(0);
    expect(resp.statusText).toBe('Cancelled');
  });

  it('decideLoadTestStatusText matches cancelled/aborted/complete rules', () => {
    expect(decideLoadTestStatusText({ cancelled: true, aborted: false })).toBe('Load Test Cancelled');
    expect(decideLoadTestStatusText({ cancelled: false, aborted: true })).toBe('Load Test Aborted');
    expect(decideLoadTestStatusText({ cancelled: false, aborted: false })).toBe('Load Test Complete');
  });

  it('buildLoadTestSummaryResponse computes responseTime and JSON body', () => {
    const metrics: LoadTestMetrics = {
      totalRequests: 2,
      successfulRequests: 2,
      failedRequests: 0,
      requestsPerSecond: 1,
      averageResponseTime: 10,
      p50: 10,
      p95: 10,
      p99: 10,
      minResponseTime: 10,
      maxResponseTime: 10,
      errorRate: 0,
      duration: 2
    };

    const resp = buildLoadTestSummaryResponse({
      metrics,
      results: { startTime: 1000, endTime: 2500 },
      statusText: 'Load Test Complete',
      method: 'GET',
      url: 'https://example.com/api',
      name: 'healthCheck'
    });

    expect(resp.status).toBe(200);
    expect(resp.responseTime).toBe(1500);
    expect(resp.body).toContain('"totalRequests"');
    expect(resp.requestPreview?.method).toBe('GET (Load Test)');
    expect(resp.requestPreview?.url).toBe('https://example.com/api');
    expect(resp.processedUrl).toBe('https://example.com/api');
  });
});
