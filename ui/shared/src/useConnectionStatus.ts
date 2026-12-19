/**
 * Whether the daemon answers, independent of any session or event stream
 * (a stream only reports once subscribed, and says nothing about a daemon that
 * went away between events).
 *
 * The default probe is the unauthenticated /__version endpoint, which does no
 * work. A failed check is retried sooner than a healthy one is re-confirmed, so
 * the banner clears promptly once the daemon is back. A check that takes longer
 * than five seconds is abandoned with a `TimeoutError` DOMException.
 */
import { useCallback, useEffect, useRef, useState } from 'react';

export type ConnectionState = 'checking' | 'connected' | 'disconnected';

/** Resolves when the daemon answered; rejects with why it did not. */
export type ConnectionProbe = (signal: AbortSignal) => Promise<void>;

export interface ConnectionCheck {
  status: ConnectionState;
  /** Why the last check failed; null while connected or checking. */
  error: unknown;
  /** Checks now instead of waiting for the next one. */
  recheck: () => void;
}

export const HEALTHY_INTERVAL_MS = 15_000;
export const RETRY_INTERVAL_MS = 5_000;
export const CHECK_TIMEOUT_MS = 5_000;

export const probeVersion: ConnectionProbe = async (signal) => {
  const response = await fetch('/__version', {
    cache: 'no-store',
    headers: { Accept: 'application/json' },
    signal,
  });
  // An unread no-store body stays in flight and keeps the page busy.
  await response.body?.cancel();
  if (!response.ok) throw new Error(`HTTP ${response.status}`);
};

/** `probe` must be stable (a module-level function). */
export function useConnectionStatus(probe: ConnectionProbe = probeVersion): ConnectionCheck {
  const [status, setStatus] = useState<ConnectionState>('checking');
  const [error, setError] = useState<unknown>(null);
  const checkNow = useRef<(() => void) | null>(null);

  useEffect(() => {
    const disposed = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    // A recheck while a check is in flight supersedes it: only the latest one
    // reports and schedules the next.
    let latest = 0;

    const check = async (): Promise<void> => {
      clearTimeout(timer);
      const generation = ++latest;
      const attempt = new AbortController();
      const deadline = setTimeout(
        () => attempt.abort(new DOMException('The daemon did not answer in time', 'TimeoutError')),
        CHECK_TIMEOUT_MS,
      );
      const onDispose = (): void => attempt.abort();
      disposed.signal.addEventListener('abort', onDispose);
      let failure: unknown = null;
      try {
        await probe(attempt.signal);
      } catch (err) {
        failure = attempt.signal.aborted ? attempt.signal.reason : err;
      } finally {
        clearTimeout(deadline);
        disposed.signal.removeEventListener('abort', onDispose);
      }
      if (disposed.signal.aborted || generation !== latest) return;
      setStatus(failure === null ? 'connected' : 'disconnected');
      setError(failure);
      timer = setTimeout(
        () => void check(),
        failure === null ? HEALTHY_INTERVAL_MS : RETRY_INTERVAL_MS,
      );
    };

    checkNow.current = () => void check();
    void check();
    return () => {
      disposed.abort();
      clearTimeout(timer);
    };
  }, [probe]);

  const recheck = useCallback(() => checkNow.current?.(), []);
  return { status, error, recheck };
}
