import { describe, expect, it } from 'vitest';
import { parseRunOutput } from '../src/cli';
import { escapeHtml, formatBody, formatBytes, formatDuration, outcome, renderResponseHtml, summarize } from '../src/render';

const ATTACK = '<script>alert("x")</script><img src=x onerror=\'alert(1)\'>&amp;';

function result(overrides: Record<string, unknown> = {}) {
  return parseRunOutput(
    JSON.stringify({
      requestName: 'getUser',
      method: 'GET',
      url: 'https://x.test/users/1',
      status: 200,
      statusText: '200 OK',
      headers: { 'Content-Type': 'application/json' },
      body: '{"id":1,"name":"Ada"}',
      responseTime: 12,
      timing: { dnsLookup: 1, tcpConnect: 1, tlsHandshake: 2, timeToFirstByte: 6, contentTransfer: 2, total: 12 },
      size: 21,
      ...overrides,
    })
  )[0];
}

/** Fails if any tag other than the ones the page itself writes is present. */
function expectNoForeignMarkup(html: string) {
  const body = html.slice(html.indexOf('<body>'));
  const tags = new Set([...body.matchAll(/<\/?([a-zA-Z][\w-]*)/g)].map((m) => m[1].toLowerCase()));
  for (const tag of tags) {
    expect(['body', 'html', 'h1', 'p', 'div', 'span', 'strong', 'section', 'details', 'summary', 'pre', 'table', 'tr', 'th', 'td', 'ul', 'li']).toContain(tag);
  }
  expect(body).not.toMatch(/<script|<img|<iframe|onerror\s*=\s*['"]?alert|javascript:/i);
}

describe('escapeHtml', () => {
  it('escapes every character that can open markup or an attribute', () => {
    expect(escapeHtml(`<a href="x" title='y'>&</a>`)).toBe('&lt;a href=&quot;x&quot; title=&#39;y&#39;&gt;&amp;&lt;/a&gt;');
    expect(escapeHtml(undefined)).toBe('');
    expect(escapeHtml(5)).toBe('5');
  });
});

describe('renderResponseHtml', () => {
  it('shows status, time, size, headers and a pretty body', () => {
    const html = renderResponseHtml([result()], { file: 'users.http', environment: 'dev' });
    expect(html).toContain('200 OK');
    expect(html).not.toContain('200 200 OK');
    expect(html).toContain('12 ms');
    expect(html).toContain('21 B');
    expect(html).toContain('users.http');
    expect(html).toContain('environment dev');
    expect(html).toContain('<th>Content-Type</th><td>application/json</td>');
    expect(html).toContain('{\n  &quot;id&quot;: 1,\n  &quot;name&quot;: &quot;Ada&quot;\n}');
    expect(html).toContain('Time to first byte');
  });

  it('allows no scripts', () => {
    const html = renderResponseHtml([result()]);
    expect(html).toContain(`content="default-src 'none'; style-src 'unsafe-inline';"`);
    expect(html).not.toMatch(/<script/i);
  });

  it('escapes a hostile response body', () => {
    const html = renderResponseHtml([result({ body: ATTACK, headers: { 'Content-Type': 'text/html' } })]);
    expect(html).toContain('&lt;script&gt;alert(&quot;x&quot;)&lt;/script&gt;');
    expect(html).toContain('&amp;amp;');
    expectNoForeignMarkup(html);
  });

  it('escapes hostile JSON after pretty-printing', () => {
    const html = renderResponseHtml([result({ body: JSON.stringify({ html: ATTACK, '</pre><script>': 1 }) })]);
    expect(html).toContain('&lt;/pre&gt;&lt;script&gt;');
    expectNoForeignMarkup(html);
  });

  it('escapes every other field that comes from outside', () => {
    const html = renderResponseHtml(
      [
        result({
          requestName: ATTACK,
          method: ATTACK,
          url: `https://x.test/?q=${ATTACK}`,
          statusText: ATTACK,
          contentType: ATTACK,
          headers: { [ATTACK]: ATTACK },
          error: ATTACK,
          warnings: [ATTACK],
          assertions: [{ passed: false, message: ATTACK, stage: ATTACK }],
          scriptLogs: [{ level: ATTACK, source: ATTACK, message: ATTACK }],
        }),
        result({ isBinary: true, contentType: ATTACK, body: ATTACK }),
      ],
      { file: ATTACK, environment: ATTACK }
    );
    expectNoForeignMarkup(html);
    expect(html.split('&lt;script&gt;').length).toBeGreaterThan(12);
  });

  it('escapes run errors and their detail', () => {
    const html = renderResponseHtml([], { file: 'a.http', error: ATTACK, detail: ATTACK });
    expectNoForeignMarkup(html);
    expect(html).toContain('&lt;script&gt;');
  });

  it('shows tests and script logs', () => {
    const html = renderResponseHtml([
      result({
        assertions: [
          { passed: true, message: 'status is 200', stage: 'post' },
          { passed: false, message: 'has a name', stage: 'post' },
        ],
        scriptLogs: [{ level: 'warn', source: 'pre', message: 'careful' }],
      }),
    ]);
    expect(html).toContain('Tests (1/2 passed)');
    expect(html).toMatch(/class="ok"><span class="tag">PASS<\/span>status is 200/);
    expect(html).toMatch(/class="failed"><span class="tag">FAIL<\/span>has a name/);
    expect(html).toContain('Script log (1)');
    expect(html).toContain('careful');
  });

  it('shows each step of a chain and opens the last body', () => {
    const html = renderResponseHtml([
      result({ requestName: 'login' }),
      result({ requestName: 'cart', skipped: true, status: 0, error: 'skipped: login failed' }),
      result({ requestName: 'order', status: 500, statusText: '500 Internal Server Error', error: 'boom' }),
    ]);
    expect(html).toContain('Step 1 of 3');
    expect(html).toContain('Step 3 of 3');
    expect(html).toContain('3 requests, 1 passed, 1 failed, 1 skipped');
    expect(html).toContain('<span class="badge skipped">Skipped</span>');
    expect(html).toContain('<span class="badge failed">500 Internal Server Error</span>');
    expect(html.match(/<details open><summary>Body<\/summary>/g)).toHaveLength(1);
    expect(html.match(/<details><summary>Body<\/summary>/g)).toHaveLength(1);
  });

  it('does not print binary bodies and handles an empty one', () => {
    expect(renderResponseHtml([result({ isBinary: true, contentType: 'image/png', body: '\u0000PNG' })])).toContain(
      'Binary response (image/png), 21 B. Not shown.'
    );
    expect(renderResponseHtml([result({ body: '' })])).toContain('No body.');
    expect(renderResponseHtml([])).toContain('No requests were run.');
  });

  it('cuts off very large bodies', () => {
    const html = renderResponseHtml([result({ body: 'a'.repeat(2_100_000), headers: {} })]);
    expect(html).toContain('Body cut off');
    expect(html.length).toBeLessThan(2_050_000);
  });
});

describe('formatting', () => {
  it('pretty-prints JSON by content type or by shape', () => {
    expect(formatBody('{"a":[1,2]}', 'application/json')).toEqual({ text: '{\n  "a": [\n    1,\n    2\n  ]\n}', language: 'json' });
    expect(formatBody(' [1] ', '').language).toBe('json');
    expect(formatBody('"just a string"', 'application/problem+json').language).toBe('json');
  });

  it('leaves other and broken bodies alone', () => {
    expect(formatBody('{not json', 'application/json')).toEqual({ text: '{not json', language: 'text' });
    expect(formatBody('<a>1</a>', 'text/xml')).toEqual({ text: '<a>1</a>', language: 'text' });
    expect(formatBody('', 'application/json').text).toBe('');
  });

  it('formats sizes and durations', () => {
    expect([formatBytes(0), formatBytes(1023), formatBytes(1536), formatBytes(5 * 1024 * 1024)]).toEqual(['0 B', '1023 B', '1.5 KB', '5.0 MB']);
    expect([formatDuration(0), formatDuration(999.4), formatDuration(1500)]).toEqual(['0 ms', '999 ms', '1.50 s']);
  });

  it('classifies results', () => {
    expect(outcome(result())).toBe('ok');
    expect(outcome(result({ status: 302 }))).toBe('redirect');
    expect(outcome(result({ status: 404 }))).toBe('failed');
    expect(outcome(result({ status: 0, error: 'refused' }))).toBe('failed');
    expect(outcome(result({ skipped: true }))).toBe('skipped');
    expect(summarize([result(), result({ status: 404 })])).toBe('2 requests, 2 passed');
    expect(summarize([result()])).toBe('1 request, 1 passed');
  });
});
