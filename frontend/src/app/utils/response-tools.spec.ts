import { filterJson } from './json-filter';
import { htmlToText, markHtml } from './mark-text';
import { requestToCode } from './code-export';
import { curlToHttp } from './curl-parser';

describe('filterJson', () => {
  const data = {
    items: [{ id: 1, name: 'Ada', tags: ['x'] }, { id: 2, name: 'Bob', price: 12.5 }, { id: 3, 'odd key': null }],
    meta: { id: 9, total: 3 },
  };
  const get = (path: string) => filterJson(data, path).matches;

  it.each([
    ['$', [data]],
    ['', [data]],
    ['$.meta.total', [3]],
    ['meta.total', [3]],
    ['items[0].name', ['Ada']],
    ['items[-1].id', [3]],
    ['items[*].name', ['Ada', 'Bob']],
    ['items.length', [3]],
    ["items[2]['odd key']", [null]],
    ['..id', [1, 2, 3, 9]],
    ['items[?(@.price > 10)].name', ['Bob']],
    ["items[?(@.name == 'Ada')].id", [1]],
    ['items[?(@.name contains "o")].id', [2]],
    ['items[?(@.tags[0])].id', [1]],
    ['items[?(@.id != 2)].id', [1, 3]],
    ['nope.nothing', []],
    ['constructor', []],
  ])('%s', (path, expected) => expect(get(path)).toEqual(expected));

  it('says whether several values were asked for', () => {
    expect(filterJson(data, 'meta').many).toBe(false);
    expect(filterJson(data, 'items[*]').many).toBe(true);
  });

  it('explains invalid paths', () => {
    expect(() => get('items[')).toThrow(/Can't read the path/);
    expect(() => get('items[?(@.a')).toThrow(/not closed/);
    expect(() => get('items[?(1)]')).toThrow(/condition/);
  });

  it('copes with deep documents', () => {
    let deep: any = { hit: 1 };
    for (let i = 0; i < 20000; i++) deep = { a: deep };
    expect(filterJson(deep, '..hit').matches).toEqual([1]);
  });
});

describe('markHtml', () => {
  it('marks matches across tags and entities', () => {
    expect(markHtml('<b>na</b>me &lt;x&gt; Name', 'name')).toBe('<b><mark>na</mark></b><mark>me</mark> &lt;x&gt; <mark>Name</mark>');
    expect(markHtml('a &lt;b', '<B')).toBe('a <mark>&lt;b</mark>');
  });
  it('never matches markup', () => {
    expect(markHtml('<span class="k">v</span>', 'span')).toBe('<span class="k">v</span>');
  });
  it('keeps its place when lowercasing changes the length', () => {
    expect(markHtml('İab', 'ab')).toBe('İ<mark>ab</mark>');
    expect(markHtml('<i>İİ</i>x😀y', 'X😀')).toBe('<i>İİ</i><mark>x😀</mark>y');
    expect(markHtml('aİb', 'i')).toBe('a<mark>İ</mark>b');
  });
  it('restores plain text', () => {
    expect(htmlToText('<i>&lt;a &amp;amp;&gt;</i>')).toBe('<a &amp;>');
  });
});

describe('requestToCode', () => {
  const request = { method: 'POST', url: 'https://x.test/a?b=1', headers: { 'X-A': "it's" }, body: '{"a":"é\n"}' };
  it('round-trips through curl', () => {
    const http = curlToHttp(requestToCode({ ...request, body: 'plain' }, 'curl'));
    expect(http).toContain("POST https://x.test/a?b=1\nX-A: it's");
    expect(http).toContain('\n\nplain');
  });
  it('keeps GET when there is a body', () => {
    expect(requestToCode({ ...request, method: 'GET', body: '{}' }, 'curl')).toContain('curl -X GET ');
    expect(requestToCode({ ...request, method: 'GET', body: '' }, 'curl')).toMatch(/^curl 'https/);
  });
  it('writes repeated headers separately', () => {
    const repeated = { method: 'GET', url: 'https://x.test', headers: { 'X-A': '1\n2', Cookie: 'a=1\nb=2' } };
    expect(requestToCode(repeated, 'curl')).toContain("-H 'X-A: 1' \\\n  -H 'X-A: 2'");
    expect(requestToCode(repeated, 'http')).toContain('X-A: 1\nX-A: 2');
    const js = requestToCode(repeated, 'javascript');
    expect(JSON.parse(js.slice(js.indexOf('{'), js.indexOf(');\n'))).headers).toEqual([['X-A', '1'], ['X-A', '2'], ['Cookie', 'a=1'], ['Cookie', 'b=2']]);
    const python = requestToCode(repeated, 'python');
    expect(python).toContain('"X-A": "1, 2"');
    expect(python).toContain('"Cookie": "a=1; b=2"');
    expect(python).toContain('# requests cannot repeat a header, so these are combined into one line: X-A, Cookie\n');
  });
  it('writes the other formats', () => {
    expect(requestToCode(request, 'javascript')).toContain('"X-A": "it\'s"');
    expect(requestToCode(request, 'python')).toContain('data="{\\"a\\":\\"é\\n\\"}".encode()');
    expect(requestToCode({ ...request, method: 'GRAPHQL' }, 'python')).toContain('"POST"');
    expect(requestToCode(request, 'http')).toBe('POST https://x.test/a?b=1\nX-A: it\'s\n\n{"a":"é\n"}');
  });
});
