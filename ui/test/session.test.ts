import { readFileSync } from 'node:fs';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { apiErrorFromBody, responseToApiError } from '../src/errors.js';
import { HOLD_LIMIT_MS, SessionUndecidedError } from '../src/refresh.js';
import {
  CSRF_HEADER,
  createSession,
  type SessionOptions,
  SIGN_IN_WAIT_MS,
} from '../src/session.js';

const refusal = (status: number, body: object = {}): Response =>
  new Response(JSON.stringify({ message: 'Refused.', ...body }), { status });

/** A daemon that keys the CSRF token to the access token, as roots `pkg/session` does. */
class Daemon {
  /** The access token in the cookies the tabs share; '' once it lapsed. */
  cookie = 'a1';
  live = 'a1';
  /** What the refresh route answers instead of renewing. */
  refreshRefusal: number | null = null;
  /** Holds an answer back until it is called. */
  hold: (() => Promise<void>) | null = null;
  readonly log: string[] = [];

  signIn(access: string): void {
    this.cookie = access;
    this.live = access;
  }

  refresh = async (): Promise<Response> => {
    this.log.push('refresh');
    if (this.refreshRefusal !== null) return refusal(this.refreshRefusal);
    this.signIn(`${this.live}+`);
    return new Response(JSON.stringify({ csrfToken: `csrf-${this.live}` }));
  };

  readToken = async (): Promise<string> => {
    this.log.push('token');
    const { cookie } = this;
    const hold = this.hold;
    this.hold = null;
    await hold?.();
    if (cookie !== this.live && cookie === '') {
      throw apiErrorFromBody(401, { message: 'No session.' });
    }
    return `csrf-${cookie}`;
  };

  read = async (): Promise<Response> => {
    this.log.push('read');
    return this.cookie === this.live ? new Response('ok') : refusal(401);
  };

  write = async (token: string): Promise<Response> => {
    this.log.push(`write ${token}`);
    if (this.cookie !== this.live) return refusal(401);
    if (token !== `csrf-${this.live}`) return refusal(403, { field: 'X-CSRF-Token' });
    return new Response('ok');
  };
}

let daemon: Daemon;
const over = vi.fn<() => void>();

function openTab(options: Partial<SessionOptions> = {}) {
  return createSession({ readToken: () => daemon.readToken(), onSessionOver: over, ...options });
}

function gate(): { opened: Promise<void>; open: () => void } {
  let open = () => {};
  const opened = new Promise<void>((resolve) => {
    open = resolve;
  });
  return { opened, open };
}

const write = { write: true };
const status = async (answer: Promise<Response>): Promise<number> => (await answer).status;

beforeEach(() => {
  daemon = new Daemon();
  over.mockReset();
  vi.stubGlobal('fetch', () => daemon.refresh());
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('the CSRF token', () => {
  test('travels in the header the daemon reads', () => {
    // pkg/csrf's Go test holds csrf.HeaderName against the same file.
    const fixture = new URL('../../pkg/csrf/testdata/header-name', import.meta.url);
    expect(CSRF_HEADER).toBe(readFileSync(fixture, 'utf8').trim());
  });

  test('is read once for the writes of a session, and not for a read', async () => {
    const tab = openTab();
    tab.begin();
    expect(await status(tab.send(daemon.read))).toBe(200);
    expect(await status(tab.send(daemon.write, write))).toBe(200);
    expect(await status(tab.send(daemon.write, write))).toBe(200);
    expect(daemon.log).toEqual(['read', 'token', 'write csrf-a1', 'write csrf-a1']);
  });

  test('comes with the sign-in when the daemon sends it along', async () => {
    const tab = openTab();
    tab.begin('csrf-a1');
    expect(await status(tab.send(daemon.write, write))).toBe(200);
    expect(daemon.log).toEqual(['write csrf-a1']);
  });

  test('is read once for writes sent together', async () => {
    const tab = openTab();
    tab.begin();
    await Promise.all([tab.send(daemon.write, write), tab.send(daemon.write, write)]);
    expect(daemon.log.filter((line) => line === 'token')).toHaveLength(1);
  });

  test('of an old session is not kept when its answer comes after the change', async () => {
    const tab = openTab();
    tab.begin();
    const answer = gate();
    daemon.hold = () => answer.opened;
    const old = tab.send(daemon.write, write).catch((error: unknown) => error);
    daemon.signIn('b1');
    tab.begin();
    answer.open();
    await old;
    daemon.log.length = 0;
    expect(await status(tab.send(daemon.write, write))).toBe(200);
    expect(daemon.log).toEqual(['token', 'write csrf-b1']);
  });

  test('that failed to load for an old session leaves the new read alone', async () => {
    const answers = [gate(), gate()];
    let reads = 0;
    const tab = openTab({
      readToken: async () => {
        const mine = reads;
        reads += 1;
        await answers[mine]?.opened;
        if (mine === 0) throw new TypeError('Failed to fetch');
        return daemon.readToken();
      },
    });
    tab.begin();
    const old = tab.send(daemon.write, write).catch((error: unknown) => error);
    tab.renewed();
    const first = tab.send(daemon.write, write);
    answers[0]?.open();
    await old;
    const second = tab.send(daemon.write, write);
    answers[1]?.open();
    expect([await status(first), await status(second)]).toEqual([200, 200]);
    expect(reads).toBe(2);
  });

  test('that could not be read is asked for again by the next write', async () => {
    const readToken = vi
      .fn(daemon.readToken)
      .mockRejectedValueOnce(new TypeError('Failed to fetch'));
    const tab = openTab({ readToken });
    tab.begin();
    await expect(tab.send(daemon.write, write)).rejects.toThrow('Failed to fetch');
    expect(await status(tab.send(daemon.write, write))).toBe(200);
  });
});

describe('a write refused for its token', () => {
  test('is sent once more with the token of the session another tab renewed', async () => {
    const tab = openTab();
    tab.begin('csrf-a1');
    daemon.signIn('a2');
    expect(await status(tab.send(daemon.write, write))).toBe(200);
    expect(daemon.log).toEqual(['write csrf-a1', 'token', 'write csrf-a2']);
  });

  test('is never sent a third time', async () => {
    const tab = openTab();
    tab.begin();
    const stale = () => refusal(403, { field: CSRF_HEADER });
    const send = vi
      .fn(() => Promise.resolve(new Response('ok')))
      .mockResolvedValueOnce(stale())
      .mockResolvedValueOnce(stale());
    expect(await status(tab.send(send, write))).toBe(403);
    expect(send).toHaveBeenCalledTimes(2);
    expect(over).not.toHaveBeenCalled();
  });

  test('is not sent a fourth time when a renewal comes between', async () => {
    const tab = openTab();
    tab.begin();
    const stale = () => refusal(403, { field: CSRF_HEADER });
    const send = vi
      .fn(() => Promise.resolve(new Response('ok')))
      .mockResolvedValueOnce(stale())
      .mockResolvedValueOnce(refusal(401))
      .mockResolvedValueOnce(stale());
    expect(await status(tab.send(send, write))).toBe(403);
    expect(send).toHaveBeenCalledTimes(3);
    expect(daemon.log).toContain('refresh');
  });

  test('shares the new token with another refused for the same old one', async () => {
    const tab = openTab();
    tab.begin('csrf-a1');
    daemon.signIn('a2');
    const late = gate();
    const slow = tab.send(async (token) => {
      const answer = await daemon.write(token);
      if (token === 'csrf-a1') await late.opened;
      return answer;
    }, write);
    expect(await status(tab.send(daemon.write, write))).toBe(200);
    late.open();
    expect(await status(slow)).toBe(200);
    expect(daemon.log.filter((line) => line === 'token')).toHaveLength(1);
  });

  test('renews the session when the second try finds it lapsed', async () => {
    const tab = openTab();
    tab.begin('csrf-old');
    const send = vi.fn(async (token: string) => {
      const answer = await daemon.write(token);
      if (token === 'csrf-old') daemon.cookie = '';
      return answer;
    });
    expect(await status(tab.send(send, write))).toBe(200);
    expect(daemon.log).toEqual(['write csrf-old', 'token', 'refresh', 'token', 'write csrf-a1+']);
  });

  test('is recognised when the transport throws', async () => {
    const tab = openTab();
    tab.begin('csrf-a1');
    daemon.signIn('a2');
    const send = async (token: string): Promise<string> => {
      const answer = await daemon.write(token);
      if (!answer.ok) throw await responseToApiError(answer);
      return 'saved';
    };
    expect(await tab.send(send, write)).toBe('saved');
  });
});

describe('what is never sent again', () => {
  test('a read, whatever its refusal names', async () => {
    const tab = openTab();
    tab.begin();
    const send = vi.fn(() => Promise.resolve(refusal(403, { field: CSRF_HEADER })));
    expect(await status(tab.send(send))).toBe(403);
    expect(send).toHaveBeenCalledOnce();
  });

  test('a refusal whose body the request has read', async () => {
    const tab = openTab();
    tab.begin();
    const send = vi.fn(async () => {
      const answer = refusal(403, { field: CSRF_HEADER });
      await answer.text();
      return answer;
    });
    expect(await status(tab.send(send, write))).toBe(403);
    expect(send).toHaveBeenCalledOnce();
  });

  test('a body key that has the name of the header', async () => {
    const tab = openTab();
    tab.begin();
    const failure = apiErrorFromBody(400, { message: 'Unknown field.', field: CSRF_HEADER });
    const send = vi.fn(() => Promise.reject(failure));
    await expect(tab.send(send, write)).rejects.toBe(failure);
    expect(send).toHaveBeenCalledOnce();
  });

  test.each([
    ['a missing role', refusal(403)],
    ['a wrong step-up password', refusal(403, { field: 'password' })],
    ['a missing step-up', refusal(403, { field: 'X-Step-Up' })],
    ['a fault', refusal(500)],
  ])('%s', async (_name, answer) => {
    const tab = openTab();
    tab.begin();
    const send = vi.fn(() => Promise.resolve(answer));
    expect(await tab.send(send, write)).toBe(answer);
    expect(send).toHaveBeenCalledOnce();
    expect(await answer.json()).toMatchObject({ message: 'Refused.' });
  });

  test.each([
    ['a lost connection', new TypeError('Failed to fetch')],
    ['a timeout', new DOMException('Timed out.', 'TimeoutError')],
    ['a cancelled request', new DOMException('Cancelled.', 'AbortError')],
  ])('%s, after which the daemon may have done the work', async (_name, failure) => {
    const tab = openTab();
    tab.begin();
    const send = vi.fn(() => Promise.reject(failure));
    await expect(tab.send(send, write)).rejects.toBe(failure);
    expect(send).toHaveBeenCalledOnce();
    expect(daemon.log).not.toContain('refresh');
  });
});

describe('a lapsed access token', () => {
  test('is renewed when the token read finds it', async () => {
    const tab = openTab();
    tab.begin();
    daemon.cookie = '';
    expect(await status(tab.send(daemon.write, write))).toBe(200);
    expect(daemon.log).toEqual(['token', 'refresh', 'token', 'write csrf-a1+']);
  });

  test('is renewed, and the token of the session before it dropped', async () => {
    const tab = openTab();
    tab.begin('csrf-a1');
    daemon.cookie = '';
    expect(await status(tab.send(daemon.write, write))).toBe(200);
    expect(daemon.log).toEqual(['write csrf-a1', 'refresh', 'token', 'write csrf-a1+']);
  });

  test('is renewed, and a token from the answer not kept after a sign-in', async () => {
    const parsed = gate();
    const tokenFrom = vi.fn(async () => {
      await parsed.opened;
      return 'csrf-a1+';
    });
    const tab = openTab({ tokenFrom });
    tab.begin('csrf-a1');
    daemon.cookie = '';
    const old = tab.send(daemon.read).catch((error: unknown) => error);
    await vi.waitFor(() => expect(tokenFrom).toHaveBeenCalledOnce());
    daemon.signIn('b1');
    tab.begin('csrf-b1');
    parsed.open();
    await old;
    daemon.log.length = 0;
    expect(await status(tab.send(daemon.write, write))).toBe(200);
    expect(daemon.log).toEqual(['write csrf-b1']);
  });

  test('is renewed, and the token taken from the answer', async () => {
    const tab = openTab({
      tokenFrom: async (answer) => ((await answer.json()) as { csrfToken: string }).csrfToken,
    });
    tab.begin('csrf-a1');
    daemon.cookie = '';
    expect(await status(tab.send(daemon.write, write))).toBe(200);
    expect(daemon.log).toEqual(['write csrf-a1', 'refresh', 'write csrf-a1+']);
  });

  test('is renewed, and the token read when the answer has none', async () => {
    const tab = openTab({ tokenFrom: () => Promise.reject(new SyntaxError('no body')) });
    tab.begin('csrf-a1');
    daemon.cookie = '';
    expect(await status(tab.send(daemon.write, write))).toBe(200);
    expect(daemon.log).toEqual(['write csrf-a1', 'refresh', 'token', 'write csrf-a1+']);
  });

  test('is renewed after a password change, whose requests still count', async () => {
    const tab = openTab();
    tab.begin('csrf-a1');
    const late = gate();
    const slow = tab.send(async () => {
      const answer = await daemon.read();
      await late.opened;
      return answer.ok && daemon.live === 'a1' ? answer : daemon.read();
    });
    daemon.live = 'b1';
    tab.renewed('csrf-b1');
    late.open();
    expect(await status(slow)).toBe(200);
    expect(over).not.toHaveBeenCalled();
  });
});

describe('a session that is over', () => {
  beforeEach(() => {
    daemon.cookie = '';
    daemon.refreshRefusal = 401;
  });

  test('is reported once, however many requests find out', async () => {
    const tab = openTab();
    tab.begin();
    const answers = await Promise.all([tab.send(daemon.read), tab.send(daemon.read)]);
    expect(answers.map((answer) => answer.status)).toEqual([401, 401]);
    await tab.send(daemon.read);
    expect(over).toHaveBeenCalledOnce();
  });

  test('is not reported to a page that was not signed in', async () => {
    expect(await status(openTab().send(daemon.read))).toBe(401);
    expect(over).not.toHaveBeenCalled();
  });

  test('is not reported for a quiet request, but for the next one', async () => {
    const tab = openTab();
    tab.begin();
    expect(await status(tab.send(daemon.read, { quiet: true }))).toBe(401);
    expect(over).not.toHaveBeenCalled();
    await tab.send(daemon.read);
    expect(over).toHaveBeenCalledOnce();
  });

  test('is recognised by a transport of its own', async () => {
    const tab = openTab();
    tab.begin();
    const check = async () => ((await daemon.read()).ok ? 'signed-in' : 'anonymous');
    const refused = (outcome: PromiseSettledResult<string>) =>
      outcome.status === 'fulfilled' && outcome.value === 'anonymous';
    expect(await tab.send(check, { refused })).toBe('anonymous');
    expect(over).toHaveBeenCalledOnce();
  });

  test('is not concluded from a refresh that settled nothing', async () => {
    daemon.refreshRefusal = 503;
    const tab = openTab();
    tab.begin();
    await expect(tab.send(daemon.read)).rejects.toBeInstanceOf(SessionUndecidedError);
    for (const quiet of [false, true]) {
      await expect(tab.send(daemon.read, { quiet, refused: () => true })).rejects.toBeInstanceOf(
        SessionUndecidedError,
      );
    }
    expect(over).not.toHaveBeenCalled();
  });
});

describe('a request of a session the page no longer has', () => {
  test('neither ends the new session nor refreshes it', async () => {
    const tab = openTab();
    tab.begin();
    const late = gate();
    const old = tab.send(async () => {
      await late.opened;
      return refusal(401);
    });
    tab.end();
    daemon.signIn('b1');
    tab.begin();
    late.open();
    expect(await status(old)).toBe(401);
    expect(over).not.toHaveBeenCalled();
    expect(daemon.log).toEqual([]);
  });

  test('is not sent for whoever signed in while it waited', async () => {
    const tab = openTab();
    tab.begin();
    const answer = gate();
    daemon.hold = () => answer.opened;
    const old = tab.send(daemon.write, write);
    tab.end();
    daemon.signIn('b1');
    tab.begin();
    answer.open();
    await expect(old).rejects.toMatchObject({ name: 'AbortError' });
    expect(daemon.log).toEqual(['token']);
  });

  test('nor sent again after a refusal', async () => {
    const tab = openTab();
    tab.begin('csrf-a1');
    const late = gate();
    const send = vi.fn(async (token: string) => {
      await late.opened;
      return daemon.write(token);
    });
    const old = tab.send(send, write);
    await vi.waitFor(() => expect(send).toHaveBeenCalledOnce());
    daemon.signIn('b1');
    tab.begin('csrf-b1');
    late.open();
    await expect(old).rejects.toMatchObject({ name: 'AbortError' });
    expect(send).toHaveBeenCalledOnce();
  });

  test('leaves the new token alone when its refresh answers late', async () => {
    const late = gate();
    const refresh = vi.fn(async () => {
      await late.opened;
      return new Response(JSON.stringify({ csrfToken: 'csrf-a2' }));
    });
    vi.stubGlobal('fetch', refresh);
    const tab = openTab({
      tokenFrom: async (answer) => ((await answer.json()) as { csrfToken: string }).csrfToken,
    });
    tab.begin('csrf-a1');
    daemon.cookie = '';
    const old = tab.send(daemon.read).catch((error: unknown) => error);
    await vi.waitFor(() => expect(refresh).toHaveBeenCalledOnce());
    daemon.signIn('b1');
    tab.begin('csrf-b1');
    late.open();
    await old;
    daemon.log.length = 0;
    expect(await status(tab.send(daemon.write, write))).toBe(200);
    expect(daemon.log).toEqual(['write csrf-b1']);
  });
});

describe('a refresh still under way when the operator signs out and in again', () => {
  /**
   * The daemon answers the old session's refresh late. Its cookies land whatever
   * the page does: a browser finishes a keepalive request the page has aborted.
   */
  function lateRefresh(cookie: string, answer: () => Response) {
    const late = gate();
    const refresh = vi.fn(async () => {
      await late.opened;
      daemon.cookie = cookie;
      return answer();
    });
    vi.stubGlobal('fetch', refresh);
    return { late, refresh };
  }

  const outcomes: [string, string, () => Response][] = [
    ['refused, which clears the cookies', '', () => refusal(401)],
    ['renewed, with cookies of its own', 'a2', () => new Response(null)],
  ];

  test.each(outcomes)(
    'is waited for after a sign-out when it is %s',
    async (_name, cookie, answer) => {
      const { late, refresh } = lateRefresh(cookie, answer);
      const tab = openTab();
      tab.begin();
      daemon.cookie = '';
      const old = tab.send(daemon.read).catch((error: unknown) => error);
      await vi.waitFor(() => expect(refresh).toHaveBeenCalledOnce());
      tab.end();
      const signIn = tab.beforeSignIn().then((release) => {
        daemon.signIn('b1');
        tab.begin();
        release();
      });
      late.open();
      await signIn;
      expect(await old).toMatchObject({ name: 'AbortError' });
      expect(await status(tab.send(daemon.read))).toBe(200);
      expect(over).not.toHaveBeenCalled();
    },
  );

  test.each(outcomes)(
    'is waited for before a sign-in when it is %s',
    async (_name, cookie, answer) => {
      const { late, refresh } = lateRefresh(cookie, answer);
      const tab = openTab();
      daemon.cookie = '';
      const early = tab.send(daemon.read);
      await vi.waitFor(() => expect(refresh).toHaveBeenCalledOnce());
      const answered = gate();
      const signIn = tab.beforeSignIn().then(async (release) => {
        daemon.signIn('b1');
        await answered.opened;
        tab.begin();
        release();
      });
      late.open();
      answered.open();
      await signIn;
      await Promise.allSettled([early]);
      expect(await status(tab.send(daemon.read))).toBe(200);
      expect(over).not.toHaveBeenCalled();
    },
  );

  test('does not count for a request of the new session that is refused', async () => {
    const { late, refresh } = lateRefresh('', () => refusal(401));
    const tab = openTab();
    tab.begin();
    daemon.cookie = '';
    const old = tab.send(daemon.read).catch((error: unknown) => error);
    await vi.waitFor(() => expect(refresh).toHaveBeenCalledOnce());
    tab.begin();
    const held = gate();
    const next = tab.send(async () => {
      await held.opened;
      return daemon.read();
    });
    late.open();
    await old;
    vi.stubGlobal('fetch', () => daemon.refresh());
    held.open();
    expect(await status(next)).toBe(200);
    expect(daemon.log).toContain('refresh');
    expect(over).not.toHaveBeenCalled();
  });

  test('holds up a sign-in only for so long', async () => {
    vi.useFakeTimers();
    try {
      const { late, refresh } = lateRefresh('', () => refusal(401));
      const tab = openTab();
      daemon.cookie = '';
      const early = tab.send(daemon.read).catch((error: unknown) => error);
      await vi.waitFor(() => expect(refresh).toHaveBeenCalledOnce());
      const ready = vi.fn((release: () => void) => release());
      const waiting = tab.beforeSignIn().then(ready);
      await vi.advanceTimersByTimeAsync(SIGN_IN_WAIT_MS - 1);
      expect(ready).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(1);
      await waiting;
      late.open();
      await early;
    } finally {
      vi.useRealTimers();
    }
  });

  test('is not there most of the time, and a sign-in goes out at once', async () => {
    vi.useFakeTimers();
    try {
      const release = await openTab().beforeSignIn();
      release();
      expect(vi.getTimerCount()).toBe(0);
    } finally {
      vi.useRealTimers();
    }
  });

  test('is waited for before a password change', async () => {
    const { late, refresh } = lateRefresh('a2', () => {
      daemon.live = 'a2';
      return new Response(null);
    });
    const tab = openTab();
    tab.begin('csrf-a1');
    daemon.cookie = '';
    const slow = tab.send(daemon.read);
    await vi.waitFor(() => expect(refresh).toHaveBeenCalledOnce());
    const changed = tab.beforeSignIn().then((release) => {
      daemon.signIn('b1');
      tab.renewed('csrf-b1');
      release();
    });
    late.open();
    await changed;
    expect(await status(slow)).toBe(200);
    daemon.log.length = 0;
    expect(await status(tab.send(daemon.write, write))).toBe(200);
    expect(daemon.log).toEqual(['write csrf-b1']);
    expect(over).not.toHaveBeenCalled();
  });

  test('is not followed by another while a password change takes its whole 15 seconds', async () => {
    vi.useFakeTimers();
    try {
      const { late, refresh } = lateRefresh('', () => refusal(401));
      const tab = openTab();
      tab.begin('csrf-a1');
      daemon.cookie = '';
      const early = tab.send(daemon.read);
      await vi.waitFor(() => expect(refresh).toHaveBeenCalledOnce());
      const before = tab.beforeSignIn();
      await vi.advanceTimersByTimeAsync(SIGN_IN_WAIT_MS);
      const release = await before;
      late.open();
      const poll = tab.send(daemon.read);
      await vi.advanceTimersByTimeAsync(15_000);
      expect(refresh).toHaveBeenCalledOnce();
      daemon.signIn('b1');
      tab.renewed('csrf-b1');
      release();
      expect(await status(early)).toBe(200);
      expect(await status(poll)).toBe(200);
      expect(over).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
    }
  });
});

describe('while the password is being changed', () => {
  /** The daemon has ended the old session, and its answer is still on the way. */
  async function changing(tab: ReturnType<typeof openTab>) {
    tab.begin('csrf-a1');
    const release = await tab.beforeSignIn();
    daemon.live = 'b1';
    return release;
  }
  const tick = () => new Promise((resolve) => setTimeout(resolve, 0));

  test('a request the old session is refused waits, and goes out in the new one', async () => {
    const tab = openTab();
    const release = await changing(tab);
    const poll = tab.send(daemon.read);
    await tick();
    expect(daemon.log).toEqual(['read']);
    daemon.signIn('b1');
    tab.renewed('csrf-b1');
    release();
    expect(await status(poll)).toBe(200);
    expect(daemon.log).toEqual(['read', 'read']);
    expect(over).not.toHaveBeenCalled();
  });

  test('so does one refused again after a refresh of its own', async () => {
    const tab = openTab();
    tab.begin('csrf-a1');
    daemon.cookie = '';
    const again = gate();
    let sent = 0;
    const poll = tab.send(async () => {
      sent += 1;
      if (sent === 2) await again.opened;
      return daemon.read();
    });
    await vi.waitFor(() => expect(sent).toBe(2));
    const release = await tab.beforeSignIn();
    daemon.live = 'b1';
    again.open();
    await tick();
    expect(over).not.toHaveBeenCalled();
    daemon.signIn('b1');
    tab.renewed('csrf-b1');
    release();
    expect(await status(poll)).toBe(200);
    expect(over).not.toHaveBeenCalled();
  });

  test('a request of the old session rejects when someone else signed in', async () => {
    const tab = openTab();
    const release = await changing(tab);
    const poll = tab.send(daemon.read);
    await tick();
    daemon.signIn('b1');
    tab.begin();
    release();
    await expect(poll).rejects.toMatchObject({ name: 'AbortError' });
    expect(daemon.log).toEqual(['read']);
  });

  test('a change that failed leaves the request to refresh as usual', async () => {
    const tab = openTab();
    tab.begin('csrf-a1');
    daemon.cookie = '';
    const release = await tab.beforeSignIn();
    const poll = tab.send(daemon.read);
    await tick();
    expect(daemon.log).toEqual(['read']);
    release();
    expect(await status(poll)).toBe(200);
    expect(daemon.log).toEqual(['read', 'refresh', 'read']);
  });

  test('the change itself renews a lapsed session without waiting for itself', async () => {
    const tab = openTab();
    tab.begin('csrf-a1');
    daemon.cookie = '';
    const release = await tab.beforeSignIn();
    const options = { ...write, replacesSession: true };
    expect(await status(tab.send(daemon.write, options))).toBe(200);
    release();
  });

  test('a change that hangs holds the others up only for so long', async () => {
    vi.useFakeTimers();
    try {
      const tab = openTab();
      tab.begin('csrf-a1');
      daemon.cookie = '';
      await tab.beforeSignIn();
      const poll = tab.send(daemon.read);
      await vi.advanceTimersByTimeAsync(HOLD_LIMIT_MS - 1);
      expect(daemon.log).toEqual(['read']);
      await vi.advanceTimersByTimeAsync(1);
      expect(await status(poll)).toBe(200);
    } finally {
      vi.useRealTimers();
    }
  });
});
