import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ErrorBoundary, type ErrorBoundaryLabels } from '../src/ErrorBoundary.js';

const LABELS: ErrorBoundaryLabels = {
  title: 'Something broke',
  description: 'Reload to carry on.',
  reload: 'Reload',
  retry: 'Try again',
  home: 'Home',
};

let failing = true;

function Fragile() {
  if (failing) throw new Error('render failed: secret path');
  return <p>recovered</p>;
}

const reload = vi.fn();

beforeEach(() => {
  failing = true;
  reload.mockReset();
  vi.stubGlobal('location', { ...window.location, reload });
  // React reports a caught render error on console.error; the boundary is the subject here.
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('ErrorBoundary', () => {
  it('renders children when nothing throws', () => {
    failing = false;
    render(
      <ErrorBoundary labels={LABELS}>
        <Fragile />
      </ErrorBoundary>,
    );
    expect(screen.getByText('recovered')).toBeDefined();
  });

  it('replaces the app with a fallback, reports the error and reloads', () => {
    const onError = vi.fn();
    render(
      <ErrorBoundary labels={LABELS} onError={onError} homeHref="/">
        <Fragile />
      </ErrorBoundary>,
    );
    const fallback = screen.getByTestId('error-boundary-fallback');
    expect(fallback.getAttribute('role')).toBe('alert');
    expect(screen.getByRole('heading', { name: 'Something broke' })).toBeDefined();
    expect(screen.getByTestId('error-boundary-home').getAttribute('href')).toBe('/');
    expect(screen.queryByTestId('error-boundary-details')).toBeNull();
    expect(onError).toHaveBeenCalledWith(
      expect.objectContaining({ message: 'render failed: secret path' }),
      expect.anything(),
    );
    fireEvent.click(screen.getByTestId('error-boundary-reload'));
    expect(reload).toHaveBeenCalledOnce();
  });

  it('shows the message only when asked, and no Home without a target', () => {
    render(
      <ErrorBoundary labels={LABELS} showDetails={true}>
        <Fragile />
      </ErrorBoundary>,
    );
    expect(screen.getByTestId('error-boundary-details').textContent).toBe(
      'render failed: secret path',
    );
    expect(screen.queryByTestId('error-boundary-home')).toBeNull();
  });

  it('wraps a long message, so all of it can be read and copied', () => {
    render(
      <ErrorBoundary labels={LABELS} showDetails={true}>
        <Fragile />
      </ErrorBoundary>,
    );
    const { classList } = screen.getByTestId('error-boundary-details');
    expect([...classList]).toEqual(
      expect.arrayContaining(['whitespace-pre-wrap', 'wrap-anywhere']),
    );
  });

  it('retries a page in place', () => {
    render(
      <ErrorBoundary labels={LABELS} variant="page" showDetails={true}>
        <Fragile />
      </ErrorBoundary>,
    );
    expect(screen.getByTestId('page-error-boundary-fallback')).toBeDefined();
    expect(screen.getByTestId('error-boundary-details')).toBeDefined();
    failing = false;
    fireEvent.click(screen.getByTestId('page-error-boundary-retry'));
    expect(screen.getByText('recovered')).toBeDefined();
  });

  it('offers only reload on a page without a retry label', () => {
    render(
      <ErrorBoundary labels={{ ...LABELS, retry: undefined }} variant="page">
        <Fragile />
      </ErrorBoundary>,
    );
    expect(screen.queryByTestId('page-error-boundary-retry')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Reload' }));
    expect(reload).toHaveBeenCalledOnce();
  });

  it('lets the product take over a fallback, or decline to', () => {
    const { unmount } = render(
      <ErrorBoundary
        labels={LABELS}
        fallback={({ error, retry }) => (
          <button type="button" onClick={retry}>{`stale: ${error.message}`}</button>
        )}
      >
        <Fragile />
      </ErrorBoundary>,
    );
    expect(screen.getByText('stale: render failed: secret path')).toBeDefined();
    failing = false;
    fireEvent.click(screen.getByRole('button'));
    expect(screen.getByText('recovered')).toBeDefined();
    unmount();
    failing = true;
    render(
      <ErrorBoundary labels={LABELS} fallback={() => null}>
        <Fragile />
      </ErrorBoundary>,
    );
    expect(screen.getByTestId('error-boundary-fallback')).toBeDefined();
  });
});
