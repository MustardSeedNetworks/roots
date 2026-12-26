// Keeps a signed-in page signed in when its access token lapses. The refresh
// token works once (roots pkg/session), so two things can end a good session:
// losing the answer that carries the next token, and losing the race to
// another tab. The request therefore outlives its page, and a refused refresh
// still gets one more try with whatever cookies the winner left. A third thing
// must not: a refresh the daemon was too busy to judge, or never answered.

import { type ApiError, responseToApiError, toApiError } from './errors.js';

/** A daemon that never answers a refresh must not hold up every request behind it. */
export const REFRESH_TIMEOUT_MS = 15_000;

/**
 * How long a held refresh waits for the request that brings a new session. One
 * that hangs must not hold up every other request on the page. Keep it above the
 * deadline the products give that request (15 s): a hold that ends first lets
 * the others refresh with the old session's token.
 */
export const HOLD_LIMIT_MS = 20_000;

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
   * once and sends it again. `send` runs twice at most in one session, and again
   * when that session was replaced meanwhile, so it must build its headers
   * itself. A refusal that comes back means the session is over: show
   * sign-in, but send no sign-out, which could end the session another tab was
   * just given.
   * When the refresh was undecided and the request is refused again,
   * it throws SessionUndecidedError.
   */
  (send: () => Promise<Response>): Promise<Response>;
  /**
   * The same for a transport whose refusal is not a Response with status 401.
   * `refused` must be true only when the daemon did nothing: the request is
   * sent again.
   * `holder` marks the request a {@link SessionRefresh.hold} is for: it would
   * otherwise wait for itself.
   */
  <T>(
    send: () => Promise<T>,
    refused: (outcome: Outcome<T>) => boolean,
    holder?: boolean,
  ): Promise<T>;
  /**
   * The page has another session now: a refresh still under way does not count
   * for a request sent from here on. It cannot be called back. Aborting a
   * keepalive request only hides its answer from the page, and the browser
   * still stores the cookies that come with it.
   */
  abandon(): void;
  /**
   * Await this before a request that brings new session cookies. No refresh
   * starts from here until the returned function is called: the daemon refuses
   * the old session's requests meanwhile, and refreshing with its token could
   * only fail. It resolves once no refresh is under way, an abandoned one
   * included, or after `wait` milliseconds: one answered later would replace the
   * new cookies. HOLD_LIMIT_MS counts from then.
   */
  hold(wait: number): Promise<() => void>;
}

/** One refresh under way. */
interface Flight {
  result: Promise<RefreshResult>;
  abandoned: boolean;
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
  let flight: Flight | null = null;
  const underWay = new Set<Flight>();
  const holds = new Set<Promise<void>>();
  // Counts the sessions the page has had.
  let session = 0;
  // The last finished refresh. A request sent before it was refused for a token
  // it already dealt with; refreshing again would only spend the new one.
  let last: RefreshResult | null = null;

  const refresh = (): Promise<RefreshResult> => {
    const run = async (): Promise<RefreshResult> => {
      try {
        const result = await redeem(url);
        if (current.abandoned) return result;
        await onSessionChanged(result);
        if (!current.abandoned) last = result;
        return result;
      } finally {
        underWay.delete(current);
        if (flight === current) flight = null;
      }
    };
    const current: Flight = { result: run(), abandoned: false };
    flight = current;
    underWay.add(current);
    return current.result;
  };

  const abandon = (): void => {
    if (flight !== null) flight.abandoned = true;
    flight = null;
    session += 1;
  };

  const settled = async (limit: number): Promise<void> => {
    if (underWay.size === 0) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const late = new Promise<void>((resolve) => {
      timer = setTimeout(resolve, limit);
    });
    await Promise.race([Promise.allSettled([...underWay].map(({ result }) => result)), late]);
    clearTimeout(timer);
  };

  const hold = async (wait: number): Promise<() => void> => {
    let resolve!: () => void;
    const promise = new Promise<void>((done) => {
      resolve = done;
    });
    holds.add(promise);
    await settled(wait);
    const release = (): void => {
      clearTimeout(timer);
      holds.delete(promise);
      resolve();
    };
    const timer = setTimeout(release, HOLD_LIMIT_MS);
    return release;
  };

  const withSession = async <T>(
    send: () => Promise<T>,
    refused: (outcome: Outcome<T>) => boolean = unauthorized,
    holder = false,
  ): Promise<T> => {
    const sentIn = session;
    const lastWhenSent = last;
    // Whether a refusal is the old session's, with a new one to send it in.
    const replaced = async (): Promise<boolean> => {
      while (!holder && holds.size > 0) await Promise.all(holds);
      return session !== sentIn;
    };

    const [first] = await Promise.allSettled([send()]);
    if (!refused(first)) return settle(first);
    if (await replaced()) return withSession(send, refused, holder);

    let result = last;
    if (result === null || result === lastWhenSent) {
      result = await (flight?.result ?? refresh());
    }
    const [second] = await Promise.allSettled([send()]);
    if (!refused(second)) return settle(second);
    if (await replaced()) return withSession(send, refused, holder);
    if (result.outcome === 'undecided') throw result.error;
    return settle(second);
  };
  return Object.assign(withSession, { abandon, hold });
}

function settle<T>(outcome: Outcome<T>): T {
  if (outcome.status === 'rejected') throw outcome.reason;
  return outcome.value;
}
