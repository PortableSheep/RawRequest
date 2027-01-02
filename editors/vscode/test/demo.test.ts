import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs';
import * as path from 'node:path';
import { describe, expect, it } from 'vitest';
import { locateRequests } from '../src/locator';
import { discoverEnvironments } from '../src/environments';

// The demo workspace is not part of every checkout; these run when it is there.
const demo = path.resolve(__dirname, '../../../demo/acme-store');

function httpFiles(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const full = path.join(dir, name);
    if (statSync(full).isDirectory()) return httpFiles(full);
    return /\.(http|rest)$/.test(name) ? [full] : [];
  });
}

describe.skipIf(!existsSync(demo))('demo/acme-store', () => {
  const files = existsSync(demo) ? httpFiles(demo) : [];

  it('every request line in the demo files is located exactly once', () => {
    for (const file of files) {
      const text = readFileSync(file, 'utf8');
      const lines = text.split(/\r?\n/);
      const found = locateRequests(text);
      // These files use a ### separator per request and keep request lines out of bodies.
      const blocks = text.split(/^###.*$/m).filter((block) =>
        /^(GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS|GRAPHQL|WEBSOCKET|WS|GRPC)\s+\S/m.test(block) || /^@mockinit\s*$/m.test(block)
      );
      expect(found.length, file).toBe(blocks.length);
      for (const r of found) {
        if (r.method !== 'MOCKINIT') expect(lines[r.requestLine].trim().toUpperCase(), file).toMatch(new RegExp(`^${r.method}\\s`));
      }
    }
  });

  it('marks every request in mock-server.http as a mock', () => {
    const found = locateRequests(readFileSync(path.join(demo, 'mock-server.http'), 'utf8'));
    expect(found.length).toBeGreaterThan(5);
    expect(found.every((r) => r.isMock)).toBe(true);
  });

  it('finds the environments of checkout.http', () => {
    const file = path.join(demo, 'orders/checkout.http');
    expect(discoverEnvironments(readFileSync(file, 'utf8'), file, demo)).toEqual(
      expect.arrayContaining(['default', 'staging'])
    );
  });
});
