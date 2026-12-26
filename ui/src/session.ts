// One signed-in session per page: the CSRF token its writes carry, and what a
// refusal says about it. Renewing a lapsed access token is refresh.ts's job.
//
// The daemon keys the CSRF token to the access token, and tabs share the
// cookies, so a page can hold a token, or an answer, that belongs to a session
// it no longer has. Everything here keeps the two apart.

import { type ApiError, responseToApiError, toApiError } from './errors.js';
import { createSessionRefresh, type Outcome, SessionUndecidedError } from './refresh.js';

/** The header a write carries its token in, as roots `apierr` names it in a refusal. */
export const CSRF_HEADER = 'X-Csrf-Token';

export interface SessionOptions {
  /** POST route that redeems the refresh cookie. */
  refreshUrl?: string;
  /**
   * Asks the daemon for the CSRF token. A refusal must reject with something
   * `toApiError` reads: an error that keeps its ApiError in a property needs
   * `code` and `message` on itself too.
   */
  readToken: () => Promise<string>;
  /** Takes the token from the answer to a refresh, for a daemon that sends it along. */
  tokenFrom?: (answer: Response) => Promise<string>;
  /**
   * The session the page was signed in with is over: show sign-in. It runs once
   * per session, and never for a page that was not signed in.
   */
  onSessionOver: () => void;
}

export interface SendOptions<T> {
  /** The request changes something, so it carries the CSRF token. */
  write?: boolean;
  /**
   * The page asked for this, not the operator (a crash report, the session
   * check on load): its refusal goes to the caller and never ends the session,
   * so it leaves no trace that would sign out another tab either.
   */
  quiet?: boolean;
  /**
   * The request itself brings a new session (a password change), sent after
   * {@link Session.beforeSignIn}. Without this it would wait for its own release
   * when its access token has lapsed.
   */
  replacesSession?: boolean;
  /**
   * Recognises an answer that means "no session" in a form of its own. The
   * daemon must have done nothing then: the request is sent again.
   */
  refused?: (outcome: Outcome<T>) => boolean;
}

export interface Session {
  /**
   * Sends a request in the session. `request` gets the CSRF token ('' for a
   * read) and runs again after a 401, once the session is renewed, and after a
   * 403 that names {@link CSRF_HEADER}, with the current token. That is safe for
   * a write: the daemon gives both answers before any handler runs. Nothing
   * else is sent again. After a timeout or a lost connection the daemon may
   * have done the work, so that failure goes to the caller.
   *
   * A `request` that throws its refusals must throw what `toApiError` reads,
   * with `field` on the error itself: a stale token it cannot see is not sent
   * again.
   *
   * `request` must build its headers and body on every run. A body that can be
   * read only once (a ReadableStream) must not go through here; a File can.
   *
   * It resolves or rejects as the request did, a final 401 included. A request
   * whose session was replaced before it could be sent rejects as aborted: it
   * must not act for whoever signed in since. A refresh that settled nothing
   * rejects with SessionUndecidedError.
   */
  send<T>(request: (csrfToken: string) => Promise<T>, options?: SendOptions<T>): Promise<T>;
  /**
   * Await this before every request that brings a new session: a sign-in, a
   * password change. It waits for a refresh still under way, whose late answer
   * would replace the new cookies, and holds back any other until the returned
   * function is called. Call that in a `finally`, after `begin` or `renewed`:
   * the requests held back then go out in the new session, or reject as aborted
   * when someone else signed in.
   *
   * The cost: a sign-in can start up to SIGN_IN_WAIT_MS late while a refresh
   * hangs, and a request refused meanwhile waits for the sign-in, for at most
   * HOLD_LIMIT_MS.
   */
  beforeSignIn(): Promise<() => void>;
  /** The page signed in, or found on load that it already was. */
  begin(csrfToken?: string): void;
  /**
   * The same operator goes on in a new session: the password was changed.
   * Requests of the old session carry on in the new one. For a session that may
   * belong to someone else, call `begin`.
   */
  renewed(csrfToken?: string): void;
  /** The page signed out. */
  end(): void;
}

function unauthenticated(outcome: Outcome<unknown>): boolean {
  return outcome.status === 'fulfilled'
    ? outcome.value instanceof Response && outcome.value.status === 401
    : toApiError(outcome.reason).code === 'unauthenticated';
}

async function staleToken(outcome: Outcome<unknown>): Promise<boolean> {
  let error: ApiError;
  if (outcome.status === 'rejected') {
    error = toApiError(outcome.reason);
  } else if (outcome.value instanceof Response && outcome.value.status === 403) {
    // A body the request has already read cannot say, so it stays a refusal.
    if (outcome.value.bodyUsed) return false;
    error = await responseToApiError(outcome.value.clone());
  } else {
    return false;
  }
  return (
    error.code === 'permission_denied' && error.field?.toLowerCase() === CSRF_HEADER.toLowerCase()
  );
}

function settle<T>(outcome: Outcome<T>): T {
  if (outcome.status === 'rejected') throw outcome.reason;
  return outcome.value;
}

/**
 * How long a sign-in waits for a refresh under way. An answer later than this
 * can still end the new session, and the operator signs in again.
 */
export const SIGN_IN_WAIT_MS = 3_000;

/** One per page. */
export function createSession({
  refreshUrl,
  readToken,
  tokenFrom,
  onSessionOver,
}: SessionOptions): Session {
  let signedIn = false;
  // Counts sign-ins and sign-outs: a request belongs to the one it started in.
  let session = 0;
  // Counts everything that can change the token: an answer from before the
  // last change is not kept.
  let change = 0;
  let token = '';
  let reading: Promise<string> | null = null;

  const setToken = (next = ''): void => {
    change += 1;
    token = next;
    reading = null;
  };

  const currentToken = (): Promise<string> => {
    if (token !== '') return Promise.resolve(token);
    if (reading !== null) return reading;
    const started = change;
    const read = readToken()
      .then((answer) => {
        if (change === started) token = answer;
        return answer;
      })
      .finally(() => {
        if (reading === read) reading = null;
      });
    reading = read;
    return read;
  };

  const withSession = createSessionRefresh({
    ...(refreshUrl === undefined ? {} : { url: refreshUrl }),
    onSessionChanged: async (result) => {
      setToken();
      if (result.outcome !== 'refreshed' || !tokenFrom) return;
      const started = change;
      // Without a usable token in the answer, the next write reads it.
      const issued = await tokenFrom(result.answer).catch(() => '');
      if (change === started) token = issued;
    },
  });

  const renewed = (csrfToken?: string): void => {
    withSession.abandon();
    setToken(csrfToken);
  };

  const replace = (next: boolean, csrfToken?: string): void => {
    signedIn = next;
    session += 1;
    renewed(csrfToken);
  };

  const send = async <T>(
    request: (csrfToken: string) => Promise<T>,
    {
      write = false,
      quiet = false,
      replacesSession = false,
      refused = unauthenticated,
    }: SendOptions<T> = {},
  ): Promise<T> => {
    const sentIn = session;
    // Once per send, a renewed session included: its token was just read.
    let resent = false;

    const run = async (): Promise<T> => {
      const sent = write ? await currentToken() : '';
      if (session !== sentIn) {
        throw new DOMException('The session changed before the request was sent.', 'AbortError');
      }
      const [outcome] = await Promise.allSettled([request(sent)]);
      if (!write || resent || !(await staleToken(outcome))) return settle(outcome);
      resent = true;
      if (token === sent) setToken();
      return run();
    };

    const lapsed = (outcome: Outcome<T>): boolean => session === sentIn && refused(outcome);

    const [outcome] = await Promise.allSettled([withSession(run, lapsed, replacesSession)]);
    const undecided =
      outcome.status === 'rejected' && outcome.reason instanceof SessionUndecidedError;
    if (signedIn && !quiet && session === sentIn && !undecided && refused(outcome)) {
      replace(false);
      onSessionOver();
    }
    return settle(outcome);
  };

  return {
    send,
    beforeSignIn: () => withSession.hold(SIGN_IN_WAIT_MS),
    begin: (csrfToken) => replace(true, csrfToken),
    renewed,
    end: () => replace(false),
  };
}
