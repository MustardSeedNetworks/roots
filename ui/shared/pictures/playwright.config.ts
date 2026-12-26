import { defineConfig, devices } from '@playwright/test';
import { SCREENSHOT_MATCH } from '../src/e2e/screenshots.js';

/**
 * The pictures of every component. Only CI's pinned Playwright container writes
 * them (README, "Pictures"): a Mac draws the same text differently.
 */
const port = 6010;

export default defineConfig({
  testDir: '.',
  testMatch: 'pictures.spec.ts',
  outputDir: '../test-results',
  snapshotPathTemplate: '{testDir}/__screenshots__/{arg}{ext}',
  updateSnapshots: 'none',
  forbidOnly: !!process.env.CI,
  reporter: 'list',
  fullyParallel: true,
  use: { timezoneId: 'UTC', baseURL: `http://127.0.0.1:${port}`, ...devices['Desktop Chrome'] },
  expect: { toHaveScreenshot: SCREENSHOT_MATCH },
  webServer: {
    command: `node ../node_modules/vite/bin/vite.js preview --host 127.0.0.1 --port ${port} --strictPort`,
    url: `http://127.0.0.1:${port}/`,
    reuseExistingServer: !process.env.CI,
  },
});
