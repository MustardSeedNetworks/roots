import { defineConfig } from 'vitest/config';

export default defineConfig({
  test: {
    environment: 'jsdom',
    setupFiles: ['test/strict-console.ts', 'test/waiting.ts'],
    // Above what one findBy may take (test/waiting.ts), so that a failure names
    // the element and not the clock.
    testTimeout: 30_000,
    include: ['test/**/*.test.{ts,tsx}'],
  },
});
