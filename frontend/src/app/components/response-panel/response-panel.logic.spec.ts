import { ChainEntryPreview, Request, ResponseData } from '../../models/http.models';
import {
  formatBytesForResponsePanel,
  getChainItemsForResponsePanel,
  getPreferredExpandedEntryId,
  getStatusClassForEntry,
  getStatusLabelForEntry
} from './response-panel.logic';

describe('response-panel.logic', () => {
  describe('getChainItemsForResponsePanel', () => {
    it('returns responseData.chainItems when provided', () => {
      const chainItems: ChainEntryPreview[] = [
        {
          id: 'x',
          label: 'X',
          request: { method: 'GET', url: 'https://example.com', headers: {} },
          response: null,
          isPrimary: true
        }
      ];
      const result = getChainItemsForResponsePanel({
        status: 200,
        statusText: 'OK',
        headers: {},
        body: '',
        responseTime: 10,
        chainItems
      }, null);

      expect(result).toBe(chainItems);
    });

    it('builds a single entry from requestPreview when request is null', () => {
      const responseData: ResponseData = {
        status: 200,
        statusText: 'OK',
        headers: { 'content-type': 'application/json' },
        body: '{"ok":true}',
        responseTime: 12,
        assertions: [{ passed: true, message: 'ok', stage: 'post' }],
        requestPreview: {
          name: 'Test',
          method: 'GET',
          url: 'https://example.com',
          headers: { a: 'b' },
          body: '{"in":1}'
        }
      };

      const result = getChainItemsForResponsePanel(responseData, null);
      expect(result).toHaveLength(1);
      expect(result[0].id).toBe('Test');
      expect(result[0].label).toBe('Test');
      expect(result[0].request).toEqual({
        name: 'Test',
        method: 'GET',
        url: 'https://example.com',
        headers: { a: 'b' },
        body: '{"in":1}'
      });
      expect(result[0].response?.status).toBe(200);
      expect(result[0].response?.assertions).toEqual([{ passed: true, message: 'ok', stage: 'post' }]);
      expect(result[0].isPrimary).toBe(true);

      // Ensure clone semantics for headers
      expect(result[0].request.headers).not.toBe(responseData.requestPreview!.headers);
    });

    it('returns [] when request is null and requestPreview missing', () => {
      const result = getChainItemsForResponsePanel(
        { status: 0, statusText: '', headers: {}, body: '', responseTime: 0 },
        null
      );
      expect(result).toEqual([]);
    });

    it('builds a single entry from Request when provided', () => {
      const request: Request = {
        name: 'From Request',
        method: 'POST',
        url: 'https://example.com/p',
        headers: { h: 'v' },
        body: 'hello'
      };
      const result = getChainItemsForResponsePanel(null, request);
      expect(result).toHaveLength(1);
      expect(result[0].id).toBe('From Request');
      expect(result[0].label).toBe('From Request');
      expect(result[0].request.body).toBe('hello');
      expect(result[0].request.headers).toEqual({ h: 'v' });
      expect(result[0].isPrimary).toBe(true);
    });
  });

  describe('status formatting', () => {
    it('returns pending label/class when no response', () => {
      const entry: ChainEntryPreview = {
        id: '1',
        label: 'One',
        request: { method: 'GET', url: 'x', headers: {} },
        response: null
      };
      expect(getStatusLabelForEntry(entry)).toBe('Pending');
      expect(getStatusClassForEntry(entry)).toBe('rr-status rr-status--pending');
    });

    it('shows failed tests even when the status is fine', () => {
      const entry = {
        id: 'x', label: '', request: { method: 'GET', url: '', headers: {} }, isPrimary: true,
        response: { status: 200, statusText: '200 OK', headers: {}, body: '', responseTime: 1, assertions: [{ passed: false, message: 'a' }, { passed: true, message: 'b' }] },
      } as any;
      expect(getStatusLabelForEntry(entry)).toBe('200 OK, 1 failed test');
      expect(getStatusClassForEntry(entry)).toBe('rr-status rr-status--error');
    });

    it('classifies status ranges correctly', () => {
      const mk = (status: number): ChainEntryPreview => ({
        id: 'x',
        label: 'X',
        request: { method: 'GET', url: 'x', headers: {} },
        response: {
          status,
          statusText: 'T',
          headers: {},
          body: '',
          responseTime: 1
        }
      });

      expect(getStatusClassForEntry(mk(204))).toBe('rr-status rr-status--success');
      expect(getStatusClassForEntry(mk(301))).toBe('rr-status rr-status--warning');
      expect(getStatusClassForEntry(mk(404))).toBe('rr-status rr-status--error');
      expect(getStatusClassForEntry(mk(0))).toBe('rr-status rr-status--error');
    });
  });

  describe('getPreferredExpandedEntryId', () => {
    const entries: ChainEntryPreview[] = [
      { id: 'a', label: 'A', request: { method: 'GET', url: '/a', headers: {} }, response: null },
      { id: 'b', label: 'B', request: { method: 'GET', url: '/b', headers: {} }, response: null },
      { id: 'c', label: 'C', request: { method: 'GET', url: '/c', headers: {} }, response: null },
    ];

    it('returns null for empty entries', () => {
      expect(getPreferredExpandedEntryId([], null)).toBeNull();
      expect(getPreferredExpandedEntryId([], 'x')).toBeNull();
    });

    it('keeps current expanded id when still present', () => {
      expect(getPreferredExpandedEntryId(entries, 'b')).toBe('b');
    });

    it('falls back to last entry when current is null or missing', () => {
      expect(getPreferredExpandedEntryId(entries, null)).toBe('c');
      expect(getPreferredExpandedEntryId(entries, 'missing')).toBe('c');
    });

    it('always selects last entry when resetToLast is true (new run)', () => {
      expect(getPreferredExpandedEntryId(entries, 'b', true)).toBe('c');
    });
  });

  describe('formatBytesForResponsePanel', () => {
    it('formats bytes using 1024 units', () => {
      expect(formatBytesForResponsePanel(0)).toBe('0 B');
      expect(formatBytesForResponsePanel(1)).toBe('1 B');
      expect(formatBytesForResponsePanel(1024)).toBe('1.0 KB');
      expect(formatBytesForResponsePanel(1024 * 1024)).toBe('1.0 MB');
    });
  });

  describe('binary response preview', () => {
    it('passes isBinary and contentType through buildResponsePreview', () => {
      const responseData: ResponseData = {
        status: 200,
        statusText: 'OK',
        headers: { 'content-type': 'application/pdf' },
        body: 'dGVzdA==',
        responseTime: 50,
        size: 2048,
        isBinary: true,
        contentType: 'application/pdf',
        requestPreview: {
          method: 'GET',
          url: 'https://example.com/file.pdf',
          headers: {}
        }
      };

      const result = getChainItemsForResponsePanel(responseData, null);
      expect(result).toHaveLength(1);
      expect(result[0].response?.isBinary).toBe(true);
      expect(result[0].response?.contentType).toBe('application/pdf');
      expect(result[0].response?.size).toBe(2048);
    });

    it('does not set isBinary for text responses', () => {
      const responseData: ResponseData = {
        status: 200,
        statusText: 'OK',
        headers: {},
        body: 'hello',
        responseTime: 10,
        requestPreview: {
          method: 'GET',
          url: 'https://example.com',
          headers: {}
        }
      };

      const result = getChainItemsForResponsePanel(responseData, null);
      expect(result).toHaveLength(1);
      expect(result[0].response?.isBinary).toBeFalsy();
    });
  });
});
