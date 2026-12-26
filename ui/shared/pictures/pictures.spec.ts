import { readdirSync } from 'node:fs';
import { join } from 'node:path';
import { expect, type Page, test } from '@playwright/test';

const VARIANTS = ['light', 'dark'].flatMap((theme) => [
  { theme, name: 'desktop', width: 1280, height: 800 },
  { theme, name: 'phone', width: 390, height: 844 },
]);

async function sceneNames(page: Page): Promise<string[]> {
  await page.goto('/');
  const names = await page.locator('li a:first-child').allTextContents();
  expect(names.length).toBeGreaterThan(0);
  return names;
}

for (const { theme, name, width, height } of VARIANTS) {
  test.describe(`${theme} ${name}`, () => {
    test.use({ viewport: { width, height }, locale: 'es-ES' });

    test('every component looks as it did', async ({ page }) => {
      test.setTimeout(5 * 60_000);
      const errors: string[] = [];
      page.on('pageerror', (error) => errors.push(error.message));
      await page.clock.install({ time: new Date('2026-09-07T10:05:00Z') });
      for (const scene of await sceneNames(page)) {
        await page.goto(`/?scene=${scene}&theme=${theme}`);
        await expect(page.locator('html'), scene).toHaveAttribute('data-drawn', 'true');
        await expect
          .soft(page)
          .toHaveScreenshot(`${scene}-${theme}-${name}.png`, { fullPage: true });
      }
      expect(errors).toEqual([]);
    });
  });
}

test('there is no picture of a scene that is gone', async ({ page }, { config }) => {
  test.skip(config.updateSnapshots === 'all', 'they are being redrawn');
  const kept = readdirSync(join(import.meta.dirname, '__screenshots__')).sort();
  const wanted = (await sceneNames(page)).flatMap((scene) =>
    VARIANTS.map(({ theme, name }) => `${scene}-${theme}-${name}.png`),
  );
  expect(kept).toEqual(wanted.sort());
});
