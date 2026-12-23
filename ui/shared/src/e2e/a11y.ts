/**
 * WCAG AA on a whole page in a real browser: axe with contrast on, and what
 * axe cannot see, whether Tab reaches every control and shows where it is.
 *
 * The page must have axe loaded: `page.addInitScript({ content: axe.source })`.
 * Call `disableAnimations` too, or a colour is read mid-transition.
 */
import type { Locator, Page } from '@playwright/test';
import type axe from 'axe-core';

export interface AxeViolation {
  id: string;
  /** The start of each failing element's markup, and what to fix on it. */
  nodes: string[];
}

export interface AxeOptions {
  /** Limits the run to one element, such as an overlay on a page already checked. */
  within?: string;
}

/** Every WCAG 2.2 A and AA violation on the page. */
export async function axeViolations(
  page: Page,
  { within }: AxeOptions = {},
): Promise<AxeViolation[]> {
  return page.evaluate(async (selector) => {
    const { axe: engine } = window as unknown as { axe: typeof axe };
    const report = await engine.run(selector ? { include: [[selector]] } : document, {
      runOnly: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'],
    });
    return report.violations.map(({ id, nodes }) => ({
      id,
      nodes: nodes.map(({ html, failureSummary }) => `${html.slice(0, 160)} ${failureSummary}`),
    }));
  }, within);
}

export interface KeyboardReport {
  /** Controls Tab reached. */
  reached: number;
  /** Controls that looked the same focused as not. */
  withoutRing: string[];
  /** Visible, enabled controls no Tab press reached. */
  unreached: string[];
}

export interface KeyboardOptions {
  /** Tab presses before giving up. */
  limit?: number;
}

/**
 * Tabs through the page from the top until focus comes round again. The ring
 * may be drawn on the control, or on the parent or next sibling that stands in
 * for a visually hidden input. A radio group, tab list or toolbar is one stop:
 * arrow keys move within it. Safari tabs to buttons and links only when a
 * setting is on, so run it in chromium.
 */
export async function keyboardReport(
  page: Page,
  { limit = 200 }: KeyboardOptions = {},
): Promise<KeyboardReport> {
  await page.evaluate(() => {
    if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
    // What marks the element, or '' when it draws nothing: a reset that leaves
    // the outline's colour behind has no ring. A skip link has no ring either,
    // but shows where focus is by appearing.
    const ring = (element: Element): string => {
      const { outlineStyle, outlineWidth, outlineColor, boxShadow } = getComputedStyle(element);
      const outline =
        outlineStyle === 'none' || Number.parseFloat(outlineWidth) === 0
          ? ''
          : `${outlineStyle} ${outlineWidth} ${outlineColor}`;
      const shadow = /[1-9]\d*(?:\.\d+)?px/.test(boxShadow) ? boxShadow : '';
      const { width, height } = element.getBoundingClientRect();
      return `${outline}${shadow}${width > 1 && height > 1 ? '' : 'hidden'}`;
    };
    const unfocused = new Map<Element, string>();
    const record = (elements: Iterable<Element>): void => {
      for (const element of elements) {
        if (!unfocused.has(element)) unfocused.set(element, ring(element));
      }
    };
    record(document.querySelectorAll('*'));
    // A control that arrives with its data mid-walk is recorded as it arrives.
    new MutationObserver((mutations) => {
      for (const node of mutations.flatMap(({ addedNodes }) => [...addedNodes])) {
        if (node instanceof Element) record([node, ...node.querySelectorAll('*')]);
      }
    }).observe(document, { childList: true, subtree: true });
    Object.assign(window, {
      keyboardWalk: { ring, unfocused, reached: new Set<Element>(), withoutRing: [] },
    });
  });
  let moved = true;
  for (let presses = 0; moved && presses < limit; presses++) {
    await page.keyboard.press('Tab');
    moved = await page.evaluate(() => {
      const { keyboardWalk: walk } = window as unknown as {
        keyboardWalk: {
          ring: (element: Element) => string;
          unfocused: Map<Element, string>;
          reached: Set<Element>;
          withoutRing: string[];
        };
      };
      const focused = document.activeElement;
      if (!focused || focused === document.body || walk.reached.has(focused)) return false;
      walk.reached.add(focused);
      // An element focus itself added, such as a tooltip, looks as it did when
      // it arrived, so it is not a ring.
      const shown = [focused, focused.parentElement, focused.nextElementSibling].some((element) => {
        const before = element ? walk.unfocused.get(element) : undefined;
        if (!element || before === undefined) return false;
        const now = walk.ring(element);
        const appeared = before.endsWith('hidden') && !now.endsWith('hidden');
        return appeared || (now !== '' && !now.endsWith('hidden') && now !== before);
      });
      if (!shown) walk.withoutRing.push(focused.outerHTML.slice(0, 160));
      return true;
    });
  }
  return page.evaluate(() => {
    const { keyboardWalk: walk } = window as unknown as {
      keyboardWalk: { reached: Set<Element>; withoutRing: string[] };
    };
    const reached = [...walk.reached];
    const isReached = (element: HTMLElement): boolean => {
      const group = element.closest('[role="tablist"], [role="radiogroup"], [role="toolbar"]');
      if (group) return reached.some((stop) => group.contains(stop));
      if (element instanceof HTMLInputElement && element.type === 'radio') {
        return reached.some(
          (stop) => stop instanceof HTMLInputElement && stop.name === element.name,
        );
      }
      return walk.reached.has(element);
    };
    const controls = document.querySelectorAll<HTMLElement>(
      'a[href], button, input, select, textarea, summary',
    );
    return {
      reached: reached.length,
      withoutRing: walk.withoutRing,
      unreached: [...controls]
        .filter(
          (element) =>
            !element.matches(':disabled') &&
            !element.closest('[inert], [aria-hidden="true"]') &&
            element.checkVisibility({ visibilityProperty: true }) &&
            !isReached(element),
        )
        .map((element) => element.outerHTML.slice(0, 160)),
    };
  });
}

/** Tabs forward until `control` has focus, as someone without a pointer would. */
export async function tabTo(
  page: Page,
  control: Locator,
  { limit = 100 }: KeyboardOptions = {},
): Promise<void> {
  for (let presses = 0; presses <= limit; presses++) {
    if (await control.evaluate((element) => element === document.activeElement)) return;
    await page.keyboard.press('Tab');
  }
  throw new Error(`Tab did not reach ${control} in ${limit} presses`);
}
