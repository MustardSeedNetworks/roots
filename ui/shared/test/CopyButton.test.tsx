import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { CopyButton } from '../src/CopyButton.js';

const labels = { copy: 'Copy', copied: 'Copied', failed: 'Copy failed' };

beforeEach(() => vi.useFakeTimers());

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const button = () => screen.getByTestId('copy-button');
const announced = () => screen.getByRole('status').textContent;

async function click() {
  fireEvent.click(button());
  await act(async () => {});
}

describe('CopyButton', () => {
  it('copies the text, shows and announces it, then offers to copy again', async () => {
    const writeText = vi.fn(() => Promise.resolve());
    vi.stubGlobal('navigator', { clipboard: { writeText } });
    render(<CopyButton text="req-1" labels={labels} />);
    expect(button().textContent).toBe('Copy');
    expect(announced()).toBe('');

    await click();
    expect(writeText).toHaveBeenCalledWith('req-1');
    expect(button().textContent).toBe('Copied');
    expect(announced()).toBe('Copied');

    act(() => vi.advanceTimersByTime(2000));
    expect(button().textContent).toBe('Copy');
    expect(announced()).toBe('');
  });

  it.each([
    ['refuses', { clipboard: { writeText: () => Promise.reject(new Error('denied')) } }],
    ['is missing', {}],
  ])('shows and announces a failure when the clipboard %s, and reports why', async (_, stub) => {
    vi.stubGlobal('navigator', stub);
    const onError = vi.fn();
    render(<CopyButton text="x" labels={labels} onError={onError} />);
    await click();
    expect(button().textContent).toBe('Copy failed');
    expect(announced()).toBe('Copy failed');
    expect(onError).toHaveBeenCalledExactlyOnceWith(expect.any(Error));
  });

  it('restarts the two seconds when clicked again', async () => {
    vi.stubGlobal('navigator', { clipboard: { writeText: () => Promise.resolve() } });
    render(<CopyButton text="x" labels={labels} />);
    await click();
    act(() => vi.advanceTimersByTime(1500));
    await click();
    act(() => vi.advanceTimersByTime(1500));
    expect(button().textContent).toBe('Copied');
  });

  it('does not make an alert around it speak again when its label changes', () => {
    render(<CopyButton text="x" labels={labels} />);
    expect(button().getAttribute('aria-live')).toBe('off');
  });

  // jsdom has no layout. Measured in Chromium and WebKit, 500 rows in a 200px
  // list: a 14,970px page when the text is absolute, no change when it is fixed.
  it('takes the hidden status out of the page height', () => {
    render(<CopyButton text="x" labels={labels} />);
    expect(screen.getByRole('status').className).toContain('fixed!');
  });
});
