import { cleanup, render, screen } from '@testing-library/react';
import { type ComponentType, Suspense } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ErrorBoundary, type ErrorFallbackProps } from '../src/ErrorBoundary.js';
import { lazyPage, PageLoadError, RELOAD_KEY } from '../src/lazyPage.js';

function Loaded() {
  return <p>Loaded page</p>;
}

const staleBuild = ({ error }: ErrorFallbackProps) =>
  error instanceof PageLoadError ? <p data-testid="stale-build">Updated: reload</p> : null;

function mount(load: () => Promise<ComponentType>) {
  const Page = lazyPage(load);
  render(
    <ErrorBoundary
      variant="page"
      labels={{ title: 'Page broke', description: 'Try again.', reload: 'Reload' }}
      fallback={staleBuild}
    >
      <Suspense fallback={<p>Loading</p>}>
        <Page />
      </Suspense>
    </ErrorBoundary>,
  );
}

/** What a browser says when the page file a tab names is gone. */
const missingFile = () =>
  Promise.reject(new TypeError('Failed to fetch dynamically imported module'));

describe('lazyPage', () => {
  const reload = vi.fn();
  const originalLocation = window.location;
  const originalConsoleError = console.error;

  beforeEach(() => {
    sessionStorage.clear();
    reload.mockReset();
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: { ...originalLocation, reload },
    });
    // React logs the error a boundary caught; the boundary's output is the assertion.
    console.error = () => {};
  });

  afterEach(() => {
    cleanup();
    Object.defineProperty(window, 'location', { configurable: true, value: originalLocation });
    console.error = originalConsoleError;
  });

  it('renders the page its loader resolves', async () => {
    mount(async () => Loaded);
    expect(await screen.findByText('Loaded page')).toBeTruthy();
    expect(reload).not.toHaveBeenCalled();
  });

  // An open tab over an update: its page file name is gone, the new index is
  // served. One reload loads the new build; the tab never loops.
  it('reloads once across an update and never loops', async () => {
    mount(missingFile);
    await vi.waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
    expect(screen.getByText('Loading')).toBeTruthy();
    cleanup();

    // The reloaded document names the new build's file, which loads.
    mount(async () => Loaded);
    expect(await screen.findByText('Loaded page')).toBeTruthy();
    cleanup();

    // Had the new build's file failed too, it would say so, not reload again.
    mount(missingFile);
    expect(await screen.findByTestId('stale-build')).toBeTruthy();
    expect(reload).toHaveBeenCalledTimes(1);
  });

  it('shows the update notice when the page still fails right after the reload', async () => {
    sessionStorage.setItem(RELOAD_KEY, String(Date.now()));
    mount(missingFile);
    expect(await screen.findByTestId('stale-build')).toBeTruthy();
    expect(reload).not.toHaveBeenCalled();
  });

  it('reloads again for a later update, outside the loop window', async () => {
    sessionStorage.setItem(RELOAD_KEY, String(Date.now() - 60_000));
    mount(missingFile);
    await vi.waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
  });

  it('does not reload without session storage, so it cannot loop', async () => {
    const getItem = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new DOMException('blocked', 'SecurityError');
    });
    try {
      mount(missingFile);
      expect(await screen.findByTestId('stale-build')).toBeTruthy();
      expect(reload).not.toHaveBeenCalled();
    } finally {
      getItem.mockRestore();
    }
  });

  // WebKit rejects the page loads in flight when the user navigates away; a
  // reload then cancels the navigation they asked for.
  it('does not reload for a page load the page leaving cancelled', async () => {
    window.dispatchEvent(new Event('pagehide'));
    try {
      mount(missingFile);
      await new Promise((resolve) => setTimeout(resolve, 20));
      expect(reload).not.toHaveBeenCalled();
      expect(sessionStorage.getItem(RELOAD_KEY)).toBeNull();
    } finally {
      window.dispatchEvent(new Event('pageshow'));
    }
  });

  // A form guarding unsaved input asked the user; they chose to stay.
  it('reloads again once a guarded leave was answered "stay"', async () => {
    const guard = (event: Event) => event.preventDefault();
    window.addEventListener('beforeunload', guard);
    window.dispatchEvent(new Event('beforeunload', { cancelable: true }));
    window.removeEventListener('beforeunload', guard);
    await new Promise((resolve) => setTimeout(resolve, 0));
    mount(missingFile);
    await vi.waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
  });

  it('keeps the loader failure as the cause', () => {
    const cause = new TypeError('Failed to fetch dynamically imported module');
    const error = new PageLoadError(cause);
    expect(error.cause).toBe(cause);
    expect(error.name).toBe('PageLoadError');
  });
});
