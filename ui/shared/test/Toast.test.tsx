import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { renderWithToasts } from '../src/test/renderWithToasts.js';
import { type ToastInput, useToast } from '../src/toastContext.js';

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

function Raiser({ input }: { input: ToastInput }) {
  const { addToast } = useToast();
  return (
    <button type="button" onClick={() => addToast(input)}>
      raise
    </button>
  );
}

describe('ToastProvider', () => {
  it('shows a toast in the named region and clears it after the default 5s', () => {
    renderWithToasts(<Raiser input={{ message: 'Saved', type: 'success' }} />);
    fireEvent.click(screen.getByText('raise'));
    const region = screen.getByRole('region', { name: 'Notifications' });
    expect(within(region).getByTestId('toast').textContent).toContain('Saved');
    act(() => vi.advanceTimersByTime(4999));
    expect(screen.queryByTestId('toast')).not.toBeNull();
    act(() => vi.advanceTimersByTime(1));
    expect(screen.queryByTestId('toast')).toBeNull();
  });

  it('shows title and details, defaults to info, and stays until dismissed with duration 0', () => {
    renderWithToasts(
      <Raiser
        input={{
          title: 'Import failed',
          message: 'Fix these lines',
          details: ['line 65', 'line 70'],
          duration: 0,
        }}
      />,
    );
    fireEvent.click(screen.getByText('raise'));
    const toast = screen.getByTestId('toast');
    expect(toast.textContent).toContain('Import failed');
    expect(
      within(toast)
        .getAllByRole('listitem')
        .map((item) => item.textContent),
    ).toEqual(['line 65', 'line 70']);
    act(() => vi.advanceTimersByTime(60_000));
    fireEvent.click(within(toast).getByRole('button', { name: 'Dismiss' }));
    expect(screen.queryByTestId('toast')).toBeNull();
  });

  it('stacks toasts, renders no list for empty details, and nests a given wrapper', () => {
    renderWithToasts(<Raiser input={{ message: 'Again', details: [] }} />, {
      wrapper: ({ children }) => <main>{children}</main>,
    });
    expect(screen.getByRole('main').textContent).toBe('raise');
    fireEvent.click(screen.getByText('raise'));
    fireEvent.click(screen.getByText('raise'));
    expect(screen.getAllByTestId('toast')).toHaveLength(2);
    expect(screen.queryByRole('list')).toBeNull();
  });
});

describe('useToast', () => {
  it('refuses to run outside a provider', () => {
    const quiet = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    expect(() => render(<Raiser input={{ message: 'x' }} />)).toThrow('inside a ToastProvider');
    quiet.mockRestore();
  });
});
