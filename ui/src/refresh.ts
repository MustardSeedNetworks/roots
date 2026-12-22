// Keeps a signed-in page signed in when its access token lapses. The refresh
// token works once (roots pkg/session), so two things can end a good session:
// losing the answer that carries the next token, and losing the race to
// another tab. The request therefore outlives its page, and a refused refresh
// still gets one more try with whatever cookies the winner left.

/** A daemon that never answers a refresh must not hold up every request behind it. */
export const REFRESH_TIMEOUT_MS = 15_000;

export interface SessionRefreshOptions {
  /** POST route that redeems the refresh cookie. */
  url?: string;
  /**
   * Awaited after every refresh, before anything is sent again. `answer` is the
   * daemon's when it renewed the session, and null when it refused or could not
   * be reached. Either way the session behind the cookies may be a new one, so
   * drop the CSRF token kept for the old one, or read the new one here.
   */
  onSessionChanged(answer: Response | null): void | Promise<void>;
}

/** What a request came to: a transport may resolve or throw its refusal. */
export type Outcome<T> = PromiseSettledResult<T>;

export interface SessionRefresh {
  /**
   * Sends a request, and when it was refused for want of a session, refreshes
   * once and sends it again. `send` runs twice at most, so it must build its
   * headers itself. A second refusal is the caller's: the session is over.
   */
  (send: () => Promise<Response>): Promise<Response>;
  /** The same for a transport whose refusal is not a Response with status 401. */
  <T>(send: () => Promise<T>, refused: (outcome: Outcome<T>) => boolean): Promise<T>;
}

function unauthorized(outcome: Outcome<unknown>): boolean {
  return outcome.status === 'fulfilled' && (outcome.value as Response).status === 401;
}

/** One per page: requests refused together share one refresh. */
export function createSessionRefresh({
  url = '/api/v1/auth/refresh',
  onSessionChanged,
}: SessionRefreshOptions): SessionRefresh {
  let refreshing: Promise<void> | null = null;
  // Counts finished refreshes. A request sent before the last one was refused
  // for a token that is already replaced; refreshing again would only spend
  // the new one.
  let finished = 0;

  const refresh = async (): Promise<void> => {
    const answer = await fetch(url, {
      method: 'POST',
      credentials: 'include',
      // A reload must not lose the answer: the daemon has already spent the
      // old token, and the next one comes in this response's cookies.
      keepalive: true,
      signal: AbortSignal.timeout(REFRESH_TIMEOUT_MS),
    }).catch(() => null);
    await onSessionChanged(answer?.ok ? answer : null);
  };

  return async <T>(
    send: () => Promise<T>,
    refused: (outcome: Outcome<T>) => boolean = unauthorized,
  ): Promise<T> => {
    const sentAt = finished;
    const [outcome] = await Promise.allSettled([send()]);
    if (refused(outcome)) {
      if (finished === sentAt) {
        refreshing ??= refresh().finally(() => {
          refreshing = null;
          finished += 1;
        });
        await refreshing;
      }
      return send();
    }
    if (outcome.status === 'rejected') throw outcome.reason;
    return outcome.value;
  };
}
