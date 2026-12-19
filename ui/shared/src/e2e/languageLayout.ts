/**
 * Checks that a translated UI still fits: Spanish runs about a third longer
 * than English, and a fixed-width label clips it first.
 */
import { expect, type Page } from '@playwright/test';

/** Stores the language before any page script runs, as the language picker would. */
export async function setLanguage(page: Page, storageKey: string, lang: string): Promise<void> {
  await page.addInitScript(
    ({ key, value }) => {
      localStorage.setItem(key, value);
    },
    { key: storageKey, value: lang },
  );
}

/** The document does not scroll sideways, allowing a pixel of rounding. */
export async function expectNoHorizontalScroll(page: Page): Promise<void> {
  const { scrollWidth, clientWidth } = await page.evaluate(() => ({
    scrollWidth: document.documentElement.scrollWidth,
    clientWidth: document.documentElement.clientWidth,
  }));
  expect(scrollWidth - clientWidth, 'document scrolls sideways').toBeLessThan(2);
}

/** No element matching `selector` has visible text wider than its box. */
export async function expectNoClippedText(page: Page, selector: string): Promise<void> {
  const clipped = await page.locator(selector).evaluateAll((els) =>
    els
      .filter((el) => {
        const e = el as HTMLElement;
        return e.scrollWidth > e.clientWidth && (e.textContent ?? '').trim().length > 0;
      })
      .map((el) => (el.textContent ?? '').trim().slice(0, 80)),
  );
  expect(clipped, `${selector} elements with clipped text:\n  ${clipped.join('\n  ')}`).toEqual([]);
}
