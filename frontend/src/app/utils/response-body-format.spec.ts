import { formatResponseBody } from './response-body-format';

describe('formatResponseBody', () => {
  it('pretty-prints JSON objects and arrays', () => {
    expect(formatResponseBody('{"ok":true,"items":[1,2]}')).toBe(
      '{\n  "ok": true,\n  "items": [\n    1,\n    2\n  ]\n}'
    );
  });

  it('preserves non-JSON and malformed JSON bodies', () => {
    expect(formatResponseBody('plain text\nwith formatting')).toBe('plain text\nwith formatting');
    expect(formatResponseBody('{"broken":')).toBe('{"broken":');
  });

  it('keeps every token as sent', () => {
    expect(formatResponseBody('{"id":12345678901234567890,"n":1.0,"s":"\\u00e9 {,:}\\"","e":{},"l":[ ],"id":2}')).toBe(
      '{\n  "id": 12345678901234567890,\n  "n": 1.0,\n  "s": "\\u00e9 {,:}\\"",\n  "e": {},\n  "l": [],\n  "id": 2\n}'
    );
  });

  it('matches JSON.stringify for ordinary documents', () => {
    const value = { a: [1, [], {}, [{ b: null }], 'x\ny'], c: { d: true } };
    expect(formatResponseBody(JSON.stringify(value))).toBe(JSON.stringify(value, null, 2));
  });

  it('handles very long strings', () => {
    const body = JSON.stringify({ a: '\\"'.repeat(3_000_000) });
    expect(formatResponseBody(body).length).toBe(body.length + 5);
  });
});
