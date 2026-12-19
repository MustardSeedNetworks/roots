/**
 * Desktop density measurements for a product's Playwright density spec.
 *
 * Every measurement is per element, never on the document: a shell that is
 * `h-screen` with `overflow-hidden` clips an over-wide child instead of
 * scrolling, so the document's scrollWidth reads exactly the viewport width on
 * the defect (UI-FLEET-2 finding 1).
 *
 * The functions passed to `page.evaluate` run in the browser, so they use only
 * their argument and browser globals.
 */
import type { Page } from '@playwright/test';

export interface Overflow {
  selector: string;
  scrollWidth: number;
  clientWidth: number;
}

export interface OverflowOptions {
  /** Pixels of overflow that count as rounding in fractional layout. Default 2. */
  tolerancePx?: number;
}

/**
 * Elements whose content is wider than their box. Skipped by design:
 * `[data-phone-width-exempt]` regions, which scroll sideways on purpose;
 * anything inside a `<select>`, which webkit reports as overflowing on a long
 * option; visually-hidden 1 px boxes; `text-overflow: ellipsis` cells; and
 * `[data-touch-target-overflow]`, the help button's wider hit area.
 */
export function findHorizontalOverflow(
  page: Page,
  { tolerancePx = 2 }: OverflowOptions = {},
): Promise<Overflow[]> {
  return page.evaluate((tolerance) => {
    const visuallyHiddenPx = 2;
    const selectorFor = (el: Element): string => {
      const testId = el.getAttribute('data-testid');
      if (testId) return `[data-testid="${testId}"]`;
      const cls = el.getAttribute('class') ?? '';
      const classes = cls.split(/\s+/).filter(Boolean).slice(0, 3).join('.');
      return classes ? `${el.tagName.toLowerCase()}.${classes}` : el.tagName.toLowerCase();
    };
    const found: { selector: string; scrollWidth: number; clientWidth: number }[] = [];
    for (const el of Array.from(document.body.querySelectorAll('*'))) {
      if (el.closest('[data-phone-width-exempt], select, [data-touch-target-overflow]')) continue;
      const rect = el.getBoundingClientRect();
      if (rect.width <= visuallyHiddenPx || rect.height <= visuallyHiddenPx) continue;
      if (getComputedStyle(el).textOverflow === 'ellipsis') continue;
      if (el.scrollWidth > el.clientWidth + tolerance) {
        found.push({
          selector: selectorFor(el),
          scrollWidth: el.scrollWidth,
          clientWidth: el.clientWidth,
        });
      }
    }
    return found;
  }, tolerancePx);
}

export interface HeaderFootprintOptions {
  /**
   * The breadcrumb trail inside the page header, left out of the footprint
   * when the product's ratchet predates the trail. Omit to measure it all.
   */
  trailSelector?: string;
  /** Space between the trail and the title, left out with it. Default 0. */
  trailGapPx?: number;
}

/** The rounded height of `[data-testid="page-header"]`, or -1 when the page has none. */
export function measureHeaderFootprint(
  page: Page,
  { trailSelector, trailGapPx = 0 }: HeaderFootprintOptions = {},
): Promise<number> {
  return page.evaluate(
    ({ trail, gap }) => {
      const header = document.querySelector('[data-testid="page-header"]');
      if (!header) return -1;
      const trailEl = trail ? header.querySelector(trail) : null;
      const trailHeight = trailEl ? trailEl.getBoundingClientRect().height + gap : 0;
      return Math.round(header.getBoundingClientRect().height - trailHeight);
    },
    { trail: trailSelector ?? null, gap: trailGapPx },
  );
}
