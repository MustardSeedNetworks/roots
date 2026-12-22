// Keeps a signed-in page signed in when its access token lapses. The refresh
// token works once (roots pkg/session), so two things can end a good session:
// losing the answer that carries the next token, and losing the race to
// another tab. The request therefore outlives its page, and a refused refresh
// still gets one more try with whatever cookies the winner left. A third thing
// must not: a refresh the daemon was too busy to judge, or never answered.

import { type ApiError, responseToApiError, toApiError } from './errors.js';

/** A daemon that never answers a refresh must not hold up every request behind it. */
export const REFRESH_TIMEOUT_MS = 15_000;

/** What a refresh came to. */
export type RefreshResult =
  /** There is a new session, and this is the answer that issued it. */
  | { outcome: 'refreshed'; answer: Response }
  /** A 401: this refresh token is no good. Another tab may have spent it for a new session. */
  | { outcome: 'refused' }
  /** A 409 (another tab just redeemed the token), a 429, a 5xx or no answer: it may still be good. */
  | { outcome: 'undecided'; error: SessionUndecidedError };

/**
 * Thrown in place of a refusal when the refresh could not settle whether the
 * session is over. It is an ApiError, so the page shows what the daemon said,
 * and it must not sign anyone out.
 */
export class SessionUndecidedError extends Error implements ApiError {
  readonly code: ApiError['code'];
  declare readonly hint?: string;
  declare readonly requestId?: string;
  declare readonly retryAfter?: number;
  declare readonly status?: number;

  constructor(failure: ApiError) {
    super(failure.message);
    this.name = 'SessionUndecidedError';
    this.code = failure.code;
    Object.assign(this, failure);
  }
}

export interface SessionRefreshOptions {
  /** POST route that redeems the refresh cookie. */
  url?: string;
  /**
   * Awaited after every refresh, before anything is sent again. Whatever the
   * result, the session behind the cookies may be a new one, so drop the CSRF
   * token kept for the old one, or read the new one here.
   */
  onSessionChanged(result: RefreshResult): void | Promise<void>;
}

/** What a request came to: a transport may resolve or throw its refusal. */
export type Outcome<T> = PromiseSettledResult<T>;

export interface SessionRefresh {
  /**
   * Sends a request, and when it was refused for want of a session, refreshes
   * once and sends it again. `send` runs twice at most, so it must build its
   * headers itself. A refusal that comes back means the session is over: show
   * sign-in, but send no sign-out, which could end the session another tab was
   * just given. The daemon clears a dead session's cookies itself.
   * When the refresh was undecided and the request is refused again,
   * it throws SessionUndecidedError.
   */
  (send: () => Promise<Response>): Promise<Response>;
  /** The same for a transport whose refusal is not a Response with status 401. */
  <T>(send: () => Promise<T>, refused: (outcome: Outcome<T>) => boolean): Promise<T>;
}

function unauthorized(outcome: Outcome<unknown>): boolean {
  return outcome.status === 'fulfilled' && (outcome.value as Response).status === 401;
}

async function redeem(url: string): Promise<RefreshResult> {
  let answer: Response;
  try {
    answer = await fetch(url, {
      method: 'POST',
      credentials: 'include',
      // A reload must not lose the answer: the daemon has already spent the
      // old token, and the next one comes in this response's cookies.
      keepalive: true,
      signal: AbortSignal.timeout(REFRESH_TIMEOUT_MS),
    });
  } catch {
    // A timeout is no answer too, so both read as a server out of reach.
    return { outcome: 'undecided', error: new SessionUndecidedError(toApiError(new TypeError())) };
  }
  if (answer.ok) return { outcome: 'refreshed', answer };
  if (answer.status === 401) return { outcome: 'refused' };
  return {
    outcome: 'undecided',
    error: new SessionUndecidedError(await responseToApiError(answer)),
  };
}

/** One per page: requests refused together share one refresh. */
export function createSessionRefresh({
  url = '/api/v1/auth/refresh',
  onSessionChanged,
}: SessionRefreshOptions): SessionRefresh {
  let refreshing: Promise<RefreshResult> | null = null;
  // The last finished refresh. A request sent before it was refused for a token
  // it already dealt with; refreshing again would only spend the new one.
  let last: RefreshResult | null = null;

  const refresh = async (): Promise<RefreshResult> => {
    const result = await redeem(url);
    await onSessionChanged(result);
    last = result;
    return result;
  };

  return async <T>(
    send: () => Promise<T>,
    refused: (outcome: Outcome<T>) => boolean = unauthorized,
  ): Promise<T> => {
    const lastWhenSent = last;
    const [first] = await Promise.allSettled([send()]);
    if (!refused(first)) return settle(first);

    let result = last;
    if (result === null || result === lastWhenSent) {
      refreshing ??= refresh().finally(() => {
        refreshing = null;
      });
      result = await refreshing;
    }
    const [second] = await Promise.allSettled([send()]);
    if (result.outcome === 'undecided' && refused(second)) throw result.error;
    return settle(second);
  };
}

function settle<T>(outcome: Outcome<T>): T {
  if (outcome.status === 'rejected') throw outcome.reason;
  return outcome.value;
}
