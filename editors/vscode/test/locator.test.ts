import { readdirSync, readFileSync } from 'node:fs';
import * as path from 'node:path';
import { describe, expect, it } from 'vitest';
import { locateRequests, requestAtLine, requestLabel, splitLines } from '../src/locator';

const repo = path.resolve(__dirname, '../../..');
const corpus = path.join(repo, 'testdata/http-corpus');

interface Expected {
  requests: Array<{ name?: string; title?: string; method: string; url: string; isMock?: boolean; depends?: string }>;
}

const cases = readdirSync(corpus)
  .filter((f) => f.endsWith('.http'))
  .sort();

describe('locateRequests against testdata/http-corpus', () => {
  it('finds the corpus', () => {
    expect(cases.length).toBeGreaterThanOrEqual(6);
  });

  for (const name of cases) {
    const text = readFileSync(path.join(corpus, name), 'utf8');
    const expected = JSON.parse(readFileSync(path.join(corpus, name.replace(/\.http$/, '.json')), 'utf8')) as Expected;

    it(`${name}: same requests as the Go parser`, () => {
      const found = locateRequests(text);
      expect(
        found.map((r) => ({
          name: r.name,
          title: r.title,
          method: r.method,
          url: r.url,
          isMock: r.isMock,
          depends: r.depends,
        }))
      ).toEqual(
        expected.requests.map((r) => ({
          name: r.name,
          title: r.title,
          method: r.method,
          url: r.url,
          isMock: !!r.isMock,
          depends: r.depends,
        }))
      );
      expect(found.map((r) => r.index)).toEqual(expected.requests.map((_, i) => i + 1));
    });

    it(`${name}: the same with CRLF line endings`, () => {
      const crlf = text.replace(/\r?\n/g, '\r\n');
      expect(locateRequests(crlf).map((r) => [r.method, r.url, r.requestLine])).toEqual(
        locateRequests(text).map((r) => [r.method, r.url, r.requestLine])
      );
    });

    it(`${name}: positions point at the request lines and blocks do not overlap`, () => {
      const lines = splitLines(text);
      const found = locateRequests(lines);
      let previousEnd = 0;
      for (const r of found) {
        expect(r.startLine).toBeGreaterThanOrEqual(previousEnd);
        expect(r.startLine).toBeLessThanOrEqual(r.requestLine);
        expect(r.endLine).toBeGreaterThan(r.requestLine);
        expect(r.endLine).toBeLessThanOrEqual(lines.length);
        previousEnd = r.endLine;
        const line = lines[r.requestLine].trim();
        if (r.method === 'MOCKINIT') {
          expect(line).toBe('@mockinit');
        } else {
          expect(line.toUpperCase().startsWith(`${r.method} `)).toBe(true);
          expect(r.url.startsWith(line.slice(r.method.length).trim().replace(/\s+HTTP\/[\d.]+$/, ''))).toBe(true);
        }
      }
    });
  }
});

describe('locateRequests positions', () => {
  const text = [
    '@baseUrl = https://x.test', // 0
    '', // 1
    '### Log in', // 2
    '# @name login', // 3
    'POST {{baseUrl}}/login', // 4
    'Content-Type: application/json', // 5
    '', // 6
    '{"a": 1}', // 7
    '', // 8
    '> {', // 9
    '  setVar("t", response.json.t);', // 10
    '}', // 11
    '', // 12
    '### A mock', // 13
    '@mock', // 14
    'GET /users', // 15
    '', // 16
    '###', // 17
    '@name me', // 18
    '@depends login', // 19
    'GET {{baseUrl}}/me', // 20
    '', // 21
  ].join('\n');
  const found = locateRequests(text);

  it('reports start, request and end lines', () => {
    expect(found.map((r) => [r.index, r.startLine, r.requestLine, r.endLine])).toEqual([
      [1, 2, 4, 12],
      [2, 13, 15, 16],
      [3, 17, 20, 21],
    ]);
  });

  it('counts mocks in the index and flags them', () => {
    expect(found.map((r) => r.isMock)).toEqual([false, true, false]);
    expect(found[2].index).toBe(3);
  });

  it('reads names, titles and dependencies', () => {
    expect(found[0]).toMatchObject({ name: 'login', title: 'Log in', method: 'POST', url: '{{baseUrl}}/login' });
    expect(found[2]).toMatchObject({ name: 'me', depends: 'login' });
    expect(requestLabel(found[0])).toBe('login');
    expect(requestLabel(found[1])).toBe('A mock');
    expect(requestLabel(locateRequests('GET /x')[0])).toBe('GET /x');
  });

  it('finds the request at a cursor line', () => {
    expect(requestAtLine(found, 0)?.index).toBe(1); // above everything: the first
    expect(requestAtLine(found, 3)?.index).toBe(1);
    expect(requestAtLine(found, 10)?.index).toBe(1);
    expect(requestAtLine(found, 12)?.index).toBe(1); // blank line between blocks
    expect(requestAtLine(found, 14)?.index).toBe(2);
    expect(requestAtLine(found, 21)?.index).toBe(3);
    expect(requestAtLine([], 5)).toBeUndefined();
  });

  it('handles empty and request-free files', () => {
    expect(locateRequests('')).toEqual([]);
    expect(locateRequests('@a = 1\n# just a comment\n### nothing\n')).toEqual([]);
  });

  it('does not treat a body line that looks like a request as one', () => {
    const plain = 'POST /notes\nContent-Type: text/plain\n\nfirst\nGET /not-a-request\n';
    expect(locateRequests(plain)).toHaveLength(1);
  });

  it('splits on flow directives when there is no separator', () => {
    const text = 'POST https://x.test/a\nContent-Type: text/plain\n\nhello\n\n@retry 3\n@expect status 200\nGET https://x.test/b\n';
    expect(locateRequests(text).map((r) => [r.index, r.method, r.url, r.startLine, r.requestLine])).toEqual([
      [1, 'POST', 'https://x.test/a', 0, 0],
      [2, 'GET', 'https://x.test/b', 5, 7],
    ]);
  });

  it('treats "@auth = x" as a variable and a lowercase method as a request', () => {
    const found = locateRequests('@auth = token\n@mock = 1\nget /x\n');
    expect(found).toHaveLength(1);
    expect(found[0]).toMatchObject({ method: 'GET', url: '/x', isMock: false });
  });
});
