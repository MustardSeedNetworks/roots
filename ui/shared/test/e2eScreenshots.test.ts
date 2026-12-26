import { defineConfig } from '@playwright/test';
import { expect, it } from 'vitest';
import { SCREENSHOT_MATCH } from '../src/e2e/screenshots.js';

it('limits a screenshot by pixels, below one changed digit, whatever the page size', () => {
  const config = defineConfig({ expect: { toHaveScreenshot: SCREENSHOT_MATCH } });
  const match = config.expect?.toHaveScreenshot;
  expect(match?.maxDiffPixelRatio).toBeUndefined();
  expect(match?.maxDiffPixels).toBeLessThan(32);
});

it('counts a pixel whose colour moved a little, which Playwright alone lets pass', () => {
  expect(SCREENSHOT_MATCH.threshold).toBeGreaterThan(0);
  expect(SCREENSHOT_MATCH.threshold).toBeLessThanOrEqual(0.02);
});
