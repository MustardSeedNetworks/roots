import { defineConfig } from 'vitest/config';

export default defineConfig({
  test: {
    // Node by default: the contract tests assert Node's DOMException and file
    // URLs. The setup wizard's tests opt into jsdom with a file docblock.
    setupFiles: ['test/strict-console.ts', 'test/waiting.ts'],
    // Above what one findBy may take (test/waiting.ts), so that a failure names
    // the element and not the clock.
    testTimeout: 30_000,
    include: ['test/**/*.test.{ts,tsx}'],
  },
});
