import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  CHECK_TIMEOUT_MS,
  type ConnectionProbe,
  HEALTHY_INTERVAL_MS,
  probeVersion,
  RETRY_INTERVAL_MS,
  useConnectionStatus,
} from '../src/useConnectionStatus.js';

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

/** Lets the probe's promise chain settle under fake timers. */
async function settle(ms = 0): Promise<void> {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

describe('useConnectionStatus', () => {
  it('reports connected, then disconnected with the reason, then recovers', async () => {
    const down = new Error('refused');
    let answers = true;
    const probe = vi.fn<ConnectionProbe>(async () => {
      if (!answers) throw down;
    });
    const { result } = renderHook(() => useConnectionStatus(probe));
    expect(result.current.status).toBe('checking');
    await settle();
    expect(result.current).toMatchObject({ status: 'connected', error: null });

    answers = false;
    await settle(HEALTHY_INTERVAL_MS);
    expect(result.current).toMatchObject({ status: 'disconnected', error: down });

    // A failure is retried sooner than a healthy daemon is re-confirmed.
    answers = true;
    await settle(RETRY_INTERVAL_MS);
    expect(result.current).toMatchObject({ status: 'connected', error: null });
    expect(probe).toHaveBeenCalledTimes(3);
  });

  it('abandons a check that does not answer in time', async () => {
    const probe: ConnectionProbe = (signal) =>
      new Promise((_, reject) =>
        signal.addEventListener('abort', () => reject(new Error('aborted'))),
      );
    const { result } = renderHook(() => useConnectionStatus(probe));
    await settle(CHECK_TIMEOUT_MS);
    expect(result.current.status).toBe('disconnected');
    expect(result.current.error).toBeInstanceOf(DOMException);
    expect((result.current.error as DOMException).name).toBe('TimeoutError');
  });

  it('checks now on recheck, and the latest check wins', async () => {
    let calls = 0;
    const probe: ConnectionProbe = async () => {
      calls += 1;
      if (calls === 1) throw new Error('first');
    };
    const { result } = renderHook(() => useConnectionStatus(probe));
    act(() => result.current.recheck());
    await settle();
    expect(calls).toBe(2);
    expect(result.current.status).toBe('connected');
  });

  it('stops checking on unmount', async () => {
    const probe = vi.fn<ConnectionProbe>(
      (signal) =>
        new Promise((_, reject) => signal.addEventListener('abort', () => reject(new Error('x')))),
    );
    const { result, unmount } = renderHook(() => useConnectionStatus(probe));
    unmount();
    await settle(HEALTHY_INTERVAL_MS * 2);
    expect(probe).toHaveBeenCalledTimes(1);
    expect(result.current.status).toBe('checking');
  });

  it('probes /__version by default and treats an error status as down', async () => {
    const cancel = vi.fn(async () => undefined);
    const fetch = vi.fn(async () => ({ ok: false, status: 502, body: { cancel } }));
    vi.stubGlobal('fetch', fetch);
    await expect(probeVersion(new AbortController().signal)).rejects.toThrow('HTTP 502');
    expect(cancel).toHaveBeenCalled();
    fetch.mockResolvedValue({ ok: true, status: 200, body: null } as never);
    const { result } = renderHook(() => useConnectionStatus());
    await settle();
    expect(result.current.status).toBe('connected');
    expect(fetch).toHaveBeenCalledWith(
      '/__version',
      expect.objectContaining({ cache: 'no-store' }),
    );
  });
});
