/**
 * Renders under a ToastProvider, for tests of components that raise toasts.
 * A `wrapper` (a router, a query client) goes inside the provider.
 */
import { type RenderOptions, type RenderResult, render } from '@testing-library/react';
import type { ReactElement, ReactNode } from 'react';
import { type ToastLabels, ToastProvider } from '../Toast.js';

export const TEST_TOAST_LABELS: ToastLabels = { region: 'Notifications', dismiss: 'Dismiss' };

export function renderWithToasts(ui: ReactElement, options: RenderOptions = {}): RenderResult {
  const { wrapper: Inner } = options;
  return render(ui, {
    ...options,
    wrapper: ({ children }: { children: ReactNode }) => (
      <ToastProvider labels={TEST_TOAST_LABELS}>
        {Inner === undefined ? children : <Inner>{children}</Inner>}
      </ToastProvider>
    ),
  });
}
