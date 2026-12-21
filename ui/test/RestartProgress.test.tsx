// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { GIVE_UP_AFTER_MS, RestartProgress } from '../src/RestartProgress.js';

const copy = {
  restarting: 'Restarting',
  restartingDetail: 'Sign in again when it is back.',
  slowMessage: 'It has not come back after two minutes.',
  slowHint: 'Check that the service is running.',
  keepWaiting: 'Keep waiting',
};

const version = (startedAt: string): Response => new Response(JSON.stringify({ startedAt }));

describe('RestartProgress', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    cleanup();
    vi.useRealTimers();
  });

  test('says it is restarting, then calls onBack once startedAt changes', async () => {
    const probe = vi
      .fn<(signal: AbortSignal) => Promise<Response>>()
      .mockResolvedValueOnce(version('old'))
      .mockResolvedValue(version('new'));
    const onBack = vi.fn();
    render(<RestartProgress since="old" probe={probe} onBack={onBack} copy={copy} />);
    expect(screen.getByTestId('restart-progress-status').textContent).toBe(copy.restarting);
    expect(screen.getByRole('status')).toBeTruthy();
    await act(() => vi.advanceTimersByTimeAsync(1000));
    expect(onBack).toHaveBeenCalledOnce();
    expect(screen.queryByTestId('restart-progress-slow')).toBeNull();
  });

  test('gives up after two minutes, and Keep waiting waits again', async () => {
    let startedAt = 'old';
    const probe = vi.fn(async () => version(startedAt));
    const onBack = vi.fn();
    render(<RestartProgress since="old" probe={probe} onBack={onBack} copy={copy} />);
    await act(() => vi.advanceTimersByTimeAsync(GIVE_UP_AFTER_MS));
    const slow = screen.getByTestId('restart-progress-slow');
    expect(slow.textContent).toContain(copy.slowMessage);
    expect(slow.textContent).toContain(copy.slowHint);
    expect(screen.queryByTestId('restart-progress-status')).toBeNull();
    const probes = probe.mock.calls.length;
    await act(() => vi.advanceTimersByTimeAsync(5000));
    expect(probe).toHaveBeenCalledTimes(probes);

    startedAt = 'new';
    fireEvent.click(screen.getByTestId('restart-progress-keep-waiting'));
    expect(screen.getByTestId('restart-progress-status')).toBeTruthy();
    await act(() => vi.advanceTimersByTimeAsync(0));
    expect(onBack).toHaveBeenCalledOnce();
  });

  test('stops probing on unmount without giving up', async () => {
    const probe = vi.fn(async () => version('old'));
    const onBack = vi.fn();
    const { unmount } = render(
      <RestartProgress since="old" probe={probe} onBack={onBack} copy={copy} />,
    );
    await act(() => vi.advanceTimersByTimeAsync(1000));
    unmount();
    const probes = probe.mock.calls.length;
    await act(() => vi.advanceTimersByTimeAsync(GIVE_UP_AFTER_MS));
    expect(probe).toHaveBeenCalledTimes(probes);
    expect(onBack).not.toHaveBeenCalled();
  });
});
