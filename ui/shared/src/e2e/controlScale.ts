/**
 * Rendered checks that a page's controls and titles sit on the shared scale,
 * for a product's Playwright or Storybook spec. Like `density`, they return
 * what they find and leave the ceiling to the product, which ratchets it.
 *
 * The functions passed to `page.evaluate` run in the browser, so they use only
 * their argument and browser globals.
 */
import type { Page } from '@playwright/test';

/** Button xs, sm and md, and the `.target` touch target, in CSS pixels. */
export const CONTROL_HEIGHTS = [24, 32, 40, 44] as const;

export interface OffScaleControl {
  selector: string;
  height: number;
}

export interface ControlScaleOptions {
  heights?: readonly number[];
  /** Pixels that count as rounding in fractional layout. Default 0.5. */
  tolerancePx?: number;
}

/**
 * Visible buttons, selects and text-like inputs whose height is off the
 * scale. Skipped by design: checkbox, radio, file, hidden, range and colour
 * inputs, which the browser draws; anything inside `[data-control-scale-exempt]`;
 * and `[data-touch-target-overflow]`, the help button's wider hit area.
 */
export function findOffScaleControls(
  page: Page,
  { heights = CONTROL_HEIGHTS, tolerancePx = 0.5 }: ControlScaleOptions = {},
): Promise<OffScaleControl[]> {
  return page.evaluate(
    ({ allowed, tolerance }) => {
      const selectorFor = (el: Element): string => {
        const testId = el.getAttribute('data-testid');
        if (testId) return `[data-testid="${testId}"]`;
        const label = el.getAttribute('aria-label');
        if (label) return `${el.tagName.toLowerCase()}[aria-label="${label}"]`;
        const text = el.textContent?.trim().slice(0, 30);
        return text ? `${el.tagName.toLowerCase()} "${text}"` : el.tagName.toLowerCase();
      };
      const controls = document.querySelectorAll(
        'button, select, input:not([type="checkbox"], [type="radio"], [type="file"], [type="hidden"], [type="range"], [type="color"])',
      );
      const found: { selector: string; height: number }[] = [];
      for (const el of Array.from(controls)) {
        if (el.closest('[data-control-scale-exempt], [data-touch-target-overflow]')) continue;
        const { width, height } = el.getBoundingClientRect();
        if (width === 0 || height === 0) continue;
        if (allowed.some((h) => Math.abs(h - height) <= tolerance)) continue;
        found.push({
          selector: selectorFor(el),
          height: Math.round(height * 10) / 10,
        });
      }
      return found;
    },
    { allowed: [...heights], tolerance: tolerancePx },
  );
}

export interface TitleStyle {
  fontSize: string;
  fontWeight: string;
}

export interface OffScaleTitle extends TitleStyle {
  selector: string;
  expected: TitleStyle;
}

/**
 * Visible h1s whose size or weight differ from `.heading-1` at the current
 * viewport. The expected style is read from a probe element, so it follows the
 * breakpoint. Throws when scale.css is not loaded, which would make every
 * check pass against the browser's own h1.
 */
export function findOffScaleTitles(page: Page): Promise<OffScaleTitle[]> {
  return page.evaluate(() => {
    const probe = (className: string) => {
      const el = document.createElement('h1');
      el.className = className;
      el.style.cssText = 'position:absolute;visibility:hidden';
      document.body.append(el);
      const { fontSize, fontWeight } = getComputedStyle(el);
      el.remove();
      return { fontSize, fontWeight };
    };
    const expected = probe('heading-1');
    const plain = probe('');
    if (expected.fontSize === plain.fontSize && expected.fontWeight === plain.fontWeight) {
      throw new Error('.heading-1 has no style: import @mustardseednetworks/ui-shared/scale.css.');
    }
    const found: {
      selector: string;
      fontSize: string;
      fontWeight: string;
      expected: { fontSize: string; fontWeight: string };
    }[] = [];
    for (const el of Array.from(document.querySelectorAll('h1'))) {
      const { width, height } = el.getBoundingClientRect();
      if (width === 0 || height === 0) continue;
      const { fontSize, fontWeight } = getComputedStyle(el);
      if (fontSize === expected.fontSize && fontWeight === expected.fontWeight) continue;
      const testId = el.getAttribute('data-testid');
      const selector = testId
        ? `[data-testid="${testId}"]`
        : `h1 "${el.textContent.trim().slice(0, 30)}"`;
      found.push({ selector, fontSize, fontWeight, expected });
    }
    return found;
  });
}
