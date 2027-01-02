import * as path from 'node:path';
import { defineConfig } from 'vitest/config';

export default defineConfig({
  test: {
    include: ['test/**/*.test.ts'],
    // The real "vscode" module only exists inside the editor.
    alias: { vscode: path.resolve(__dirname, 'test/fake-vscode.ts') },
  },
});
