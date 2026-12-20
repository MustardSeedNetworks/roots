import { defineConfig } from 'vitest/config';

export default defineConfig({
  test: {
    // Node by default: the contract tests assert Node's DOMException and file
    // URLs. The setup wizard's tests opt into jsdom with a file docblock.
    setupFiles: ['test/strict-console.ts'],
    include: ['test/**/*.test.{ts,tsx}'],
  },
});
