import { curlToHttp, splitShellWords } from './curl-parser';
import { padRequestBlock, requestInsertPosition } from './http-text';
import { parseHttpFile } from '../services/parser/parse-http-file';

const convert = (command: string) => {
  const text = curlToHttp(command);
  if (!text) throw new Error('not converted');
  return parseHttpFile(text).requests[0];
};

describe('splitShellWords', () => {
  it('handles quotes, escapes and continuations', () => {
    expect(splitShellWords(`a 'b c' "d \\"e\\" $f" g\\ h $'i\\n\\u0041\\'' \\\n j''k ''`)).toEqual(['a', 'b c', 'd "e" $f', 'g h', "i\nA'", 'jk', '']);
  });
  it('rejects unfinished quotes', () => {
    expect(splitShellWords(`a 'b`)).toBeNull();
  });
});

describe('curlToHttp', () => {
  it('converts a browser copy', () => {
    const r = convert(`curl 'https://api.test/users?q=1' \\
  -H 'accept: application/json' \\
  -H 'content-type: application/json' \\
  -b 'a=1; b=2' \\
  --data-raw $'{"name":"O\\'Hara"}' \\
  --compressed`);
    expect(r).toMatchObject({ method: 'POST', url: 'https://api.test/users?q=1' });
    expect(r.headers).toEqual({ accept: 'application/json', 'content-type': 'application/json', Cookie: 'a=1; b=2' });
    expect(r.body).toBe('{\n  "name": "O\'Hara"\n}');
  });

  it('applies curl defaults', () => {
    expect(convert('curl example.com')).toMatchObject({ method: 'GET', url: 'http://example.com' });
    expect(convert('$ curl -d a=1 -d b=2 http://x.test')).toMatchObject({ method: 'POST', body: 'a=1&b=2', headers: { 'Content-Type': 'application/x-www-form-urlencoded' } });
    expect(convert(`curl -G http://x.test --data-urlencode 'q=a b&c'`)).toMatchObject({ method: 'GET', url: 'http://x.test?q=a%20b%26c' });
    expect(convert('curl -I http://x.test')).toMatchObject({ method: 'HEAD' });
    expect(convert('curl -XPUT --json {} http://x.test | jq .')).toMatchObject({ method: 'PUT', body: '{}' });
  });

  it('turns options into directives', () => {
    const r = convert(`curl -sSLk -u 'ada:p w' -k -x http://proxy:1 -m 2.5 -o out.json http://x.test`);
    expect(r.options).toMatchObject({ auth: ['basic', 'ada', 'p w'], insecure: true, proxy: 'http://proxy:1', timeout: 2500 });
    expect(r.url).toBe('http://x.test');
  });

  it('builds multipart forms', () => {
    const r = convert(`curl -F 'file=@/tmp/a b.png;type=image/png' -F note=hi https://x.test/up`);
    expect(r.headers['Content-Type']).toContain('boundary=');
    expect(r.body).toContain('filename="a b.png"\nContent-Type: image/png\n\n< /tmp/a b.png\n');
    expect(r.body).toContain('name="note"\n\nhi\n');
  });

  it('ignores everything else', () => {
    for (const text of ['curling is fun', 'GET http://x', 'curl', 'curl -v', `curl 'http://x`]) expect(curlToHttp(text)).toBeNull();
  });

  it('keeps large numbers exact', () => {
    expect(convert(`curl http://x.test -d '{"id":12345678901234567890}'`).body).toBe('{\n  "id": 12345678901234567890\n}');
  });
});

describe('inserting a request', () => {
  const file = '### a\nPOST http://a\n\nbody\n\n### b\nGET http://b\n';
  const insert = (text: string, pos: number) => {
    const at = requestInsertPosition(text, pos);
    return text.slice(0, at) + padRequestBlock(text, at, '### new\nGET http://new') + text.slice(at);
  };
  it('never splits a request', () => {
    for (let pos = 0; pos <= file.length; pos++) {
      const lineStart = file.lastIndexOf('\n', pos - 1) + 1;
      if (file.slice(lineStart).split('\n')[0].trim()) continue;
      const requests = parseHttpFile(insert(file, pos)).requests;
      expect(requests.map((r) => r.url).sort()).toEqual(['http://a', 'http://b', 'http://new']);
      expect(requests.find((r) => r.url === 'http://a')?.body).toBe('body');
    }
  });
  it('works in an empty file', () => {
    expect(insert('', 0)).toBe('### new\nGET http://new\n');
  });
});
