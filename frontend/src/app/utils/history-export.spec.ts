import { describe, it, expect } from 'vitest';
import {
  buildCurlFromHistory,
  buildHttpBlockFromHistory,
  getRequestPreviewFromHistory,
  shellQuote,
} from './history-export';
import type { HistoryItem } from '../models/http.models';

function makeItem(responseData: any): HistoryItem {
  return {
    timestamp: new Date('2025-01-01T00:00:00Z'),
    method: 'POST',
    url: 'https://api.example.com/login',
    status: 200,
    statusText: 'OK',
    responseTime: 42,
    responseData,
  } as HistoryItem;
}

describe('history-export', () => {
  const item = makeItem({
    requestPreview: {
      name: 'login',
      method: 'post',
      url: 'https://api.example.com/login',
      headers: {
        'Content-Type': 'application/json',
        Authorization: '{{secret:prod.token}}',
      },
      body: '{"user":"a"}',
      sensitiveHeaderKeys: ['Authorization'],
    },
  });

  it('extracts and normalizes the request preview', () => {
    const preview = getRequestPreviewFromHistory(item);
    expect(preview?.method).toBe('POST');
    expect(preview?.url).toBe('https://api.example.com/login');
  });

  it('returns null when no request preview exists', () => {
    expect(getRequestPreviewFromHistory(makeItem({}))).toBeNull();
    expect(buildHttpBlockFromHistory(makeItem({}))).toBeNull();
    expect(buildCurlFromHistory(makeItem({}))).toBeNull();
  });

  it('builds a .http block with masked secrets', () => {
    const block = buildHttpBlockFromHistory(item);
    expect(block).toContain('### login');
    expect(block).toContain('POST https://api.example.com/login');
    expect(block).toContain('Content-Type: application/json');
    expect(block).toContain('Authorization: ••••••••');
    expect(block).not.toContain('{{secret:prod.token}}');
    expect(block).toContain('{"user":"a"}');
  });

  it('builds a curl command with masked secrets and quoting', () => {
    const curl = buildCurlFromHistory(item);
    expect(curl).toContain("curl -X POST 'https://api.example.com/login'");
    expect(curl).toContain("-H 'Authorization: ••••••••'");
    expect(curl).toContain("--data-raw '{\"user\":\"a\"}'");
    expect(curl).not.toContain('{{secret:prod.token}}');
  });

  it('writes repeated headers separately and keeps a leading @ in the body', () => {
    const repeated = makeItem({ requestPreview: { method: 'POST', url: 'https://x.test', headers: { 'X-A': '1\n2' }, body: '@home' } });
    expect(buildCurlFromHistory(repeated)).toBe("curl -X POST 'https://x.test' -H 'X-A: 1' -H 'X-A: 2' --data-raw '@home'");
    expect(buildHttpBlockFromHistory(repeated)).toContain('X-A: 1\nX-A: 2\n\n@home');
  });

  it('shell-quotes single quotes safely', () => {
    expect(shellQuote(`it's`)).toBe(`'it'\\''s'`);
  });
});
