/**
 * React.lazy for a route's page, made to survive an update. A tab opened
 * before an update still names the previous build's page files, which the
 * server no longer has; reloading picks up the current build. The first
 * failed load reloads the document once; a failure that survives that reload
 * rejects with PageLoadError, which the page boundary's `fallback` shows as
 * an update to reload for rather than a page bug.
 *
 * A reload never discards typed input without a warning: it only happens on
 * the way into a page whose code is missing, after the router's own
 * unsaved-changes guard let the previous page go, and `location.reload()`
 * fires `beforeunload`, so a form that guards with it still gets its prompt.
 */

import { type ComponentType, type LazyExoticComponent, lazy } from 'react';

/** A page's code could not be loaded, even after the one reload. */
export class PageLoadError extends Error {
  constructor(cause: unknown) {
    super('The page code could not be loaded', { cause });
    this.name = 'PageLoadError';
  }
}

/** Remembers the reload across it; sessionStorage is per tab and per origin. */
export const RELOAD_KEY = 'msn:page-load-reload';
/** A second load failure inside this window is not an update a reload fixes. */
const RELOAD_WINDOW_MS = 30_000;

/**
 * True once the document has started to unload. A browser leaving the page
 * cancels the page loads still in flight (WebKit rejects them), and that
 * failure is the navigation, not a missing file: reloading then would cancel
 * the navigation the user asked for.
 */
let leaving = false;
if (typeof window !== 'undefined') {
  window.addEventListener('pagehide', () => {
    leaving = true;
  });
  window.addEventListener('beforeunload', (event) => {
    leaving = true;
    // A guard that asked to stay (unsaved input) may be answered "stay"; once
    // the prompt is done the page is still here and still loading pages.
    setTimeout(() => {
      if (event.defaultPrevented) leaving = false;
    }, 0);
  });
  window.addEventListener('pageshow', () => {
    leaving = false;
  });
}

/**
 * Records the reload about to happen and says whether to do it. Without
 * session storage there is no loop guard, so no automatic reload either.
 */
function claimReload(): boolean {
  try {
    const last = Number(sessionStorage.getItem(RELOAD_KEY));
    if (Date.now() - last < RELOAD_WINDOW_MS) return false;
    sessionStorage.setItem(RELOAD_KEY, String(Date.now()));
    return true;
  } catch {
    return false;
  }
}

/** Never settles: the document is being replaced. */
const pending = (): Promise<never> => new Promise<never>(() => {});

/**
 * React.lazy over a loader that resolves the page component. React.lazy
 * caches a rejection, so retrying in place can never recover; the reload can.
 */
export function lazyPage<T extends ComponentType>(load: () => Promise<T>): LazyExoticComponent<T> {
  return lazy(async () => {
    try {
      return { default: await load() };
    } catch (error) {
      if (leaving) return pending();
      if (claimReload()) {
        window.location.reload();
        return pending();
      }
      throw new PageLoadError(error);
    }
  });
}
