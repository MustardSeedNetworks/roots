import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { createSessionRefresh, type Outcome, REFRESH_TIMEOUT_MS } from '../src/refresh.js';

/**
 * A daemon with roots' session rules (each refresh token works once) and the
 * cookie jar its tabs share. A page that goes away aborts its requests, and
 * the browser drops the cookies of their answers unless they were `keepalive`.
 */
class Browser {
  access: string | null = 'access-0';
  refresh = 'refresh-0';
  live = { access: 'access-0', refresh: 'refresh-0' };
  refreshes: string[] = [];
  requests = 0;
  /** A slow network: holds the daemon's refresh answers, which then land in the order it gave them. */
  answerAfter: Promise<void> = Promise.resolve();
  private rotations = 0;

  /** fetch as a page sees it; `close` is the page going away. */
  page() {
    let open = true;
    const fetch = async (_url: string, init: RequestInit): Promise<Response> => {
      const presented = this.refresh;
      const ok = presented === this.live.refresh;
      this.refreshes.push(ok ? 'renewed' : 'refused');
      if (ok) {
        this.rotations += 1;
        this.live = { access: `access-${this.rotations}`, refresh: `refresh-${this.rotations}` };
      }
      const issued = this.live;
      await this.answerAfter;
      if (!open && init.keepalive !== true) throw new DOMException('gone', 'AbortError');
      if (ok) {
        this.access = issued.access;
        this.refresh = issued.refresh;
      }
      return new Response(null, { status: ok ? 200 : 401 });
    };
    /** An API request with the cookies the browser holds now. */
    const request = async (): Promise<Response> => {
      this.requests += 1;
      const ok = this.access === this.live.access;
      await Promise.resolve();
      return new Response(null, { status: ok ? 200 : 401 });
    };
    return {
      fetch,
      request,
      close: () => {
        open = false;
      },
    };
  }
}

let browser: Browser;
const changed = vi.fn<(answer: Response | null) => void>();

/** One tab: its own helper over the shared browser. */
function openTab() {
  const page = browser.page();
  const withSession = createSessionRefresh({ onSessionChanged: changed });
  return {
    ...page,
    get: () => {
      vi.stubGlobal('fetch', page.fetch);
      return withSession(page.request);
    },
  };
}

beforeEach(() => {
  browser = new Browser();
  changed.mockReset();
});

afterEach(() => {
  vi.unstubAllGlobals();
});

const status = async (answer: Promise<Response>): Promise<number> => (await answer).status;

/** A promise and the function that settles it. */
function gate(): { opened: Promise<void>; open: () => void } {
  let open = () => {};
  const opened = new Promise<void>((resolve) => {
    open = resolve;
  });
  return { opened, open };
}

describe('one tab', () => {
  test('a request that is answered costs no refresh', async () => {
    expect(await status(openTab().get())).toBe(200);
    expect(browser.refreshes).toEqual([]);
    expect(browser.requests).toBe(1);
  });

  test('a lapsed access token is renewed and the request sent again', async () => {
    browser.access = null;
    expect(await status(openTab().get())).toBe(200);
    expect(browser.refreshes).toEqual(['renewed']);
    expect(changed).toHaveBeenCalledOnce();
    expect(changed.mock.calls[0]?.[0]?.ok).toBe(true);
  });

  test('requests refused together share one refresh', async () => {
    browser.access = null;
    const tab = openTab();
    expect(await Promise.all([status(tab.get()), status(tab.get()), status(tab.get())])).toEqual([
      200, 200, 200,
    ]);
    expect(browser.refreshes).toEqual(['renewed']);
  });

  test('a refusal that arrives after the refresh is retried without another', async () => {
    browser.access = null;
    const tab = openTab();
    const late = gate();
    vi.stubGlobal('fetch', tab.fetch);
    const withSession = createSessionRefresh({ onSessionChanged: changed });
    let sent = 0;
    const slow = withSession(async () => {
      sent += 1;
      const answer = await tab.request();
      if (sent === 1) await late.opened;
      return answer;
    });
    expect(await status(withSession(tab.request))).toBe(200);
    late.open();
    expect(await status(slow)).toBe(200);
    expect(browser.refreshes).toEqual(['renewed']);
  });

  test('the caller waits for the product to take the new session', async () => {
    browser.access = null;
    const page = browser.page();
    vi.stubGlobal('fetch', page.fetch);
    const order: string[] = [];
    const withSession = createSessionRefresh({
      onSessionChanged: async () => {
        await Promise.resolve();
        order.push('csrf token read');
      },
    });
    await withSession(() => {
      order.push('sent');
      return page.request();
    });
    expect(order).toEqual(['sent', 'csrf token read', 'sent']);
  });

  test('a session that is over is refused once more and left to the caller', async () => {
    browser.access = null;
    browser.refresh = 'someone-elses';
    expect(await status(openTab().get())).toBe(401);
    expect(browser.refreshes).toEqual(['refused']);
    expect(browser.requests).toBe(2);
    expect(changed).toHaveBeenCalledExactlyOnceWith(null);
  });

  test('a daemon that cannot be reached is not a session that ended', async () => {
    vi.stubGlobal('fetch', () => Promise.reject(new TypeError('Failed to fetch')));
    const withSession = createSessionRefresh({ onSessionChanged: changed });
    const send = vi
      .fn<() => Promise<Response>>()
      .mockResolvedValueOnce(new Response(null, { status: 401 }))
      .mockRejectedValueOnce(new TypeError('Failed to fetch'));
    await expect(withSession(send)).rejects.toThrow('Failed to fetch');
    expect(changed).toHaveBeenCalledExactlyOnceWith(null);
  });

  test('a refresh that is never answered is given up', async () => {
    const deadline = new AbortController();
    const timeout = vi.spyOn(AbortSignal, 'timeout').mockReturnValue(deadline.signal);
    vi.stubGlobal(
      'fetch',
      (_url: string, init: RequestInit) =>
        new Promise((_, reject) => {
          init.signal?.addEventListener('abort', () => reject(init.signal?.reason));
        }),
    );
    const withSession = createSessionRefresh({ onSessionChanged: changed });
    const answer = withSession(() => Promise.resolve(new Response(null, { status: 401 })));
    await vi.waitFor(() => expect(timeout).toHaveBeenCalledWith(REFRESH_TIMEOUT_MS));
    deadline.abort();
    expect(await status(answer)).toBe(401);
    timeout.mockRestore();
  });
});

describe('the first request of a page load, with only the refresh cookie left', () => {
  test('is renewed rather than taken for signed out', async () => {
    browser.access = null;
    expect(await status(openTab().get())).toBe(200);
    expect(browser.refreshes).toEqual(['renewed']);
  });

  test('also when the session check says so in its body and not with a 401', async () => {
    browser.access = null;
    const page = browser.page();
    vi.stubGlobal('fetch', page.fetch);
    const withSession = createSessionRefresh({ onSessionChanged: changed });
    const session = await withSession(
      async () => ((await page.request()).ok ? 'authenticated' : 'anonymous'),
      (outcome) => outcome.status === 'fulfilled' && outcome.value === 'anonymous',
    );
    expect(session).toBe('authenticated');
  });

  test('a visitor with no session costs one refresh, and is signed out', async () => {
    browser.access = null;
    browser.refresh = '';
    const tab = openTab();
    expect(await status(tab.get())).toBe(401);
    expect(browser.refreshes).toEqual(['refused']);
  });
});

describe('a page that goes away while it refreshes', () => {
  test('the next page is still signed in', async () => {
    browser.access = null;
    const answered = gate();
    browser.answerAfter = answered.opened;
    const old = openTab();
    void old.get();
    await vi.waitFor(() => expect(browser.refreshes).toHaveLength(1));
    old.close();
    answered.open();
    await vi.waitFor(() => expect(browser.access).toBe('access-1'));

    expect(await status(openTab().get())).toBe(200);
    expect(browser.refreshes).toEqual(['renewed']);
  });

  test('also when the next page asks before the old answer lands', async () => {
    browser.access = null;
    const answered = gate();
    browser.answerAfter = answered.opened;
    const old = openTab();
    void old.get();
    await vi.waitFor(() => expect(browser.refreshes).toHaveLength(1));
    old.close();

    const next = openTab().get();
    await vi.waitFor(() => expect(browser.refreshes).toEqual(['renewed', 'refused']));
    answered.open();
    expect(await status(next)).toBe(200);
  });
});

describe('two tabs', () => {
  test('refreshing at once both stay signed in', async () => {
    browser.access = null;
    const answered = gate();
    browser.answerAfter = answered.opened;
    const first = openTab().get();
    await vi.waitFor(() => expect(browser.refreshes).toHaveLength(1));
    const second = openTab().get();
    await vi.waitFor(() => expect(browser.refreshes).toEqual(['renewed', 'refused']));
    answered.open();
    expect(await Promise.all([status(first), status(second)])).toEqual([200, 200]);
    expect(changed.mock.calls.map(([answer]) => answer?.ok ?? null)).toEqual([true, null]);
  });
});

describe('a transport that throws its refusal', () => {
  class Unauthenticated extends Error {}
  const refused = (outcome: Outcome<string>) =>
    outcome.status === 'rejected' && outcome.reason instanceof Unauthenticated;

  test('is renewed the same way, and its other errors pass through', async () => {
    browser.access = null;
    vi.stubGlobal('fetch', browser.page().fetch);
    const withSession = createSessionRefresh({ onSessionChanged: changed });
    const send = vi
      .fn<() => Promise<string>>()
      .mockRejectedValueOnce(new Unauthenticated())
      .mockResolvedValueOnce('surveys');
    expect(await withSession(send, refused)).toBe('surveys');
    await expect(
      withSession(() => Promise.reject(new Error('not found')), refused),
    ).rejects.toThrow('not found');
    expect(browser.refreshes).toEqual(['renewed']);
  });
});
