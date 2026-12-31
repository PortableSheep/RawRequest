import { readdirSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { parseHttpFile } from './parse-http-file';

// Golden files are produced by internal/cli/corpus_test.go, so a pass here
// means the editor and the CLI read these files identically.
const dir = resolve(process.cwd(), '../testdata/http-corpus');

describe('parser corpus shared with Go', () => {
  for (const file of readdirSync(dir).filter((f) => f.endsWith('.http'))) {
    it(file, () => {
      const parsed = parseHttpFile(readFileSync(resolve(dir, file), 'utf8'));
      const golden = JSON.parse(readFileSync(resolve(dir, file.replace(/\.http$/, '.json')), 'utf8'));
      const { fileDisplayName, ...rest } = parsed;
      const actual = {
        ...rest,
        displayName: fileDisplayName ?? '',
        requests: parsed.requests.map((r) => ({ ...r, options: r.options ?? {} })),
      };
      expect(JSON.parse(JSON.stringify(actual))).toEqual(golden);
    });
  }
});
