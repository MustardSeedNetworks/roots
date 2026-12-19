/**
 * A Page stand-in that runs each browser-side function against jsdom, so the
 * e2e helpers' evaluate bodies are tested as written. Not shipped.
 */
import type { Page, Route } from '@playwright/test';

export interface FakePage {
  page: Page;
  routes: Map<string, (route: Route) => unknown>;
}

export function fakePage(): FakePage {
  const routes = new Map<string, (route: Route) => unknown>();
  const run = <A, R>(fn: (arg: A) => R, arg: A) => Promise.resolve(fn(arg));
  const page = {
    evaluate: run,
    addInitScript: run,
    route: (url: string, handler: (route: Route) => unknown) => {
      routes.set(url, handler);
      return Promise.resolve();
    },
    locator: (selector: string) => ({
      evaluateAll: <R>(fn: (els: Element[]) => R) =>
        Promise.resolve(fn(Array.from(document.querySelectorAll(selector)))),
    }),
  };
  return { page: page as unknown as Page, routes };
}

/** Gives `el` a layout box and content width, which jsdom never computes. */
export function layout(
  el: Element,
  box: { width: number; height: number; scrollWidth?: number; clientWidth?: number },
): void {
  el.getBoundingClientRect = () => new DOMRect(0, 0, box.width, box.height);
  Object.defineProperty(el, 'clientWidth', { value: box.clientWidth ?? box.width });
  Object.defineProperty(el, 'scrollWidth', { value: box.scrollWidth ?? box.width });
}
