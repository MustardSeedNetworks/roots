import { act, cleanup, renderHook } from '@testing-library/react';
import { useLayoutEffect, useSyncExternalStore } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  eventParser,
  FIRST_RETRY_MS,
  LAST_RETRY_MS,
  SETTLED_MS,
  SILENCE_MS,
  type StreamEvent,
} from '../src/eventStream.js';
import { type EventStreamOptions, useEventStream } from '../src/useEventStream.js';

describe('eventParser', () => {
  function parse(...chunks: string[]): StreamEvent[] {
    const events: StreamEvent[] = [];
    const feed = eventParser((event) => events.push(event));
    for (const chunk of chunks) feed(chunk);
    return events;
  }
  const message = (data: string): StreamEvent => ({ type: 'message', data });

  it.each<[string, string, StreamEvent[]]>([
    ['a plain event', 'data: a\n\n', [message('a')]],
    [
      'a named event, and its name only once',
      'event: job\ndata: a\n\ndata: b\n\n',
      [{ type: 'job', data: 'a' }, message('b')],
    ],
    ['several data lines', 'data: a\ndata: b\n\n', [message('a\nb')]],
    [
      'CRLF line ends',
      'data: a\r\ndata: b\r\n\r\ndata: c\r\n\r\n',
      [message('a\nb'), message('c')],
    ],
    ['CR line ends', 'data: a\r\rdata: b\r\r', [message('a'), message('b')]],
    ['one space after the colon, not two', 'data:a\n\ndata:  b\n\n', [message('a'), message(' b')]],
    ['no comment, id or delay', ': beat\n\nid: 7\nretry: 5\ndata: a\n\n', [message('a')]],
    ['no event without data', 'event: job\n\ndata: a\n\n', [message('a')]],
    ['an empty data line', 'data\n\n', [message('')]],
    ['no event before its blank line', 'data: a\n', []],
  ])('reads %s, wherever it is split', (_, text, expected) => {
    expect(parse(text)).toEqual(expected);
    expect(parse(...text)).toEqual(expected);
    for (let at = 1; at < text.length; at += 1) {
      expect(parse(text.slice(0, at), text.slice(at))).toEqual(expected);
    }
  });

  it('refuses an event over the limit, in one line or in many', () => {
    const feed = () => eventParser(() => {}, 10);
    expect(() => feed()('data: 0123456789')).toThrow('longer than 10');
    expect(() => {
      const many = feed();
      for (let i = 0; i < 6; i += 1) many('data: ab\n');
    }).toThrow('longer than 10');
    const short = feed();
    for (let i = 0; i < 6; i += 1) short('data: ab\n\n');
  });
});

/** A daemon whose answers and streams the test holds. */
function daemon() {
  const requests: { url: string; signal: AbortSignal }[] = [];
  const streams: ReadableStreamDefaultController<Uint8Array>[] = [];
  let answer: () => Promise<Response> = () => {
    const signal = requests.at(-1)?.signal;
    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        streams.push(controller);
        signal?.addEventListener('abort', () => controller.error(signal.reason));
      },
    });
    return Promise.resolve(
      new Response(body, { headers: { 'Content-Type': 'text/event-stream; charset=utf-8' } }),
    );
  };
  const serve = answer;
  return {
    requests,
    open: (url: string, signal: AbortSignal) => {
      requests.push({ url, signal });
      return answer();
    },
    answerWith: (next: (() => Promise<Response>) | 'stream') => {
      answer = next === 'stream' ? serve : next;
    },
    send: (bytes: string | Uint8Array) =>
      streams.at(-1)?.enqueue(typeof bytes === 'string' ? new TextEncoder().encode(bytes) : bytes),
    end: () => streams.at(-1)?.close(),
  };
}

async function settle(ms = 0): Promise<void> {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

function show(state: DocumentVisibilityState): void {
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue(state);
  document.dispatchEvent(new Event('visibilitychange'));
}

describe('useEventStream', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    // The longest wait each time.
    vi.spyOn(Math, 'random').mockReturnValue(1);
  });
  afterEach(() => {
    cleanup();
    vi.useRealTimers();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  function start(options: Partial<EventStreamOptions> = {}) {
    const server = daemon();
    const onEvent = vi.fn<EventStreamOptions['onEvent']>();
    const onConnect = vi.fn<(again: boolean) => void>();
    const initialProps: EventStreamOptions = {
      url: '/events',
      open: server.open,
      onEvent,
      onConnect,
      ...options,
    };
    const hook = renderHook((props: EventStreamOptions) => useEventStream(props), { initialProps });
    return { server, onEvent, onConnect, initialProps, ...hook };
  }

  it('connects, hands over events and tells of the connection', async () => {
    const { server, result, onEvent, onConnect } = start();
    expect(result.current.status).toBe('connecting');
    await settle();
    expect(result.current.status).toBe('open');
    expect(onConnect.mock.calls).toEqual([[false]]);
    server.send('event: job\ndata: {"id":1}\n\n');
    await settle();
    expect(onEvent.mock.calls).toEqual([[{ type: 'job', data: '{"id":1}' }]]);
  });

  it('puts a character together that arrives in two halves', async () => {
    const { server, onEvent } = start();
    await settle();
    const bytes = new TextEncoder().encode('data: é\n\n');
    server.send(bytes.slice(0, 7));
    await settle();
    server.send(bytes.slice(7));
    await settle();
    expect(onEvent).toHaveBeenCalledWith({ type: 'message', data: 'é' });
  });

  it('calls the newest handler without opening the stream again', async () => {
    const { server, rerender, initialProps, onEvent } = start();
    await settle();
    const next = vi.fn();
    rerender({ ...initialProps, onEvent: next });
    server.send('data: a\n\n');
    await settle();
    expect(next).toHaveBeenCalledTimes(1);
    expect(onEvent).not.toHaveBeenCalled();
    expect(server.requests).toHaveLength(1);
  });

  it('closes the old address and opens the new one', async () => {
    const { server, rerender, initialProps } = start();
    await settle();
    rerender({ ...initialProps, url: '/events?session=2' });
    await settle();
    expect(server.requests.map(({ url, signal }) => [url, signal.aborted])).toEqual([
      ['/events', true],
      ['/events?session=2', false],
    ]);
  });

  it('sends nothing while disabled and closes at once when it becomes so', async () => {
    const { server, rerender, initialProps, result, onEvent } = start({ enabled: false });
    await settle(LAST_RETRY_MS);
    window.dispatchEvent(new Event('online'));
    act(() => result.current.reconnect());
    await settle(LAST_RETRY_MS);
    expect(result.current.status).toBe('idle');
    expect(server.requests).toHaveLength(0);

    rerender({ ...initialProps, enabled: true });
    await settle();
    expect(result.current.status).toBe('open');
    rerender({ ...initialProps, enabled: false });
    expect(server.requests[0]?.signal.aborted).toBe(true);
    expect(result.current.status).toBe('idle');
    await settle(SILENCE_MS + LAST_RETRY_MS);
    expect(server.requests).toHaveLength(1);
    expect(onEvent).not.toHaveBeenCalled();
  });

  it('hands over nothing more of a stream that a handler replaced', async () => {
    const onEvent = vi.fn(() => result.current.reconnect());
    const { server, result } = start({ onEvent });
    await settle();
    server.send('data: a\n\ndata: late\n\n');
    await settle();
    expect(onEvent).toHaveBeenCalledTimes(1);
    expect(server.requests).toHaveLength(2);
  });

  it('comes back after the stream ends, and says that it is a new connection', async () => {
    const { server, result, onConnect } = start();
    await settle();
    server.end();
    await settle();
    expect(result.current.status).toBe('reconnecting');
    await settle(FIRST_RETRY_MS);
    expect(result.current.status).toBe('open');
    expect(onConnect.mock.calls).toEqual([[false], [true]]);
  });

  it('waits twice as long after each failure, up to 30 s, and starts over after a good connection', async () => {
    const { server, result } = start();
    server.answerWith(() => Promise.reject(new TypeError('unreachable')));
    await settle();
    server.end();
    await settle();
    const waits: number[] = [];
    for (let i = 0; i < 7; i += 1) {
      const asked = server.requests.length;
      let waited = 0;
      while (server.requests.length === asked) {
        await settle(500);
        waited += 500;
      }
      waits.push(waited);
    }
    expect(waits).toEqual([1000, 2000, 4000, 8000, 16_000, 30_000, 30_000]);

    server.answerWith('stream');
    await settle(LAST_RETRY_MS);
    expect(result.current.status).toBe('open');
    await settle(SETTLED_MS);
    server.end();
    await settle();
    await settle(FIRST_RETRY_MS);
    expect(result.current.status).toBe('open');
  });

  it('does not wait less for a stream that opens and ends at once', async () => {
    const { server } = start();
    await settle();
    server.end();
    await settle();
    await settle(FIRST_RETRY_MS);
    expect(server.requests).toHaveLength(2);
    server.end();
    await settle();
    await settle(FIRST_RETRY_MS);
    expect(server.requests).toHaveLength(2);
    await settle(FIRST_RETRY_MS);
    expect(server.requests).toHaveLength(3);
  });

  it('spreads the wait between half and all of it', async () => {
    vi.mocked(Math.random).mockReturnValue(0);
    const { server } = start();
    await settle();
    server.end();
    await settle();
    await settle(FIRST_RETRY_MS / 2 - 1);
    expect(server.requests).toHaveLength(1);
    await settle(1);
    expect(server.requests).toHaveLength(2);
  });

  it('gives up a stream that goes silent, but not one that sends keep-alives', async () => {
    const { server, result } = start();
    await settle();
    for (let i = 0; i < 5; i += 1) {
      await settle(SILENCE_MS - 1);
      server.send(': heartbeat\n\n');
      await settle();
    }
    expect(server.requests).toHaveLength(1);
    await settle(SILENCE_MS);
    expect(result.current.status).toBe('reconnecting');
    expect(server.requests[0]?.signal.aborted).toBe(true);
    await settle(FIRST_RETRY_MS);
    expect(result.current.status).toBe('open');
  });

  it('waits only briefly when a good connection goes silent after earlier failures', async () => {
    const { server, initialProps, rerender, result } = start({ enabled: false });
    server.answerWith(() => Promise.reject(new TypeError('unreachable')));
    rerender({ ...initialProps, enabled: true });
    await settle(LAST_RETRY_MS);
    server.answerWith('stream');
    // To the moment it opens, or the rest of a longer step would hide a longer wait.
    while (result.current.status !== 'open') await settle(500);
    const asked = server.requests.length;
    await settle(SILENCE_MS);
    await settle(FIRST_RETRY_MS);
    expect(server.requests).toHaveLength(asked + 1);
  });

  it('gives up a request that gets no answer, and drops the answer if it comes late', async () => {
    const { server, initialProps, rerender, onConnect } = start({ enabled: false });
    let late: (response: Response) => void = () => {};
    server.answerWith(() => new Promise((resolve) => (late = resolve)));
    rerender({ ...initialProps, enabled: true });
    await settle(SILENCE_MS);
    server.answerWith('stream');
    await settle(FIRST_RETRY_MS);
    expect(server.requests).toHaveLength(2);
    const body = new ReadableStream();
    late(new Response(body, { headers: { 'Content-Type': 'text/event-stream' } }));
    await settle();
    expect(onConnect).toHaveBeenCalledTimes(1);
    await expect(body.getReader().closed).resolves.toBeUndefined();
  });

  it.each([401, 403, 404, 422])('stops at %i and hands over the answer', async (status) => {
    const { server, initialProps, rerender, result } = start({ enabled: false });
    server.answerWith(() => Promise.resolve(Response.json({ code: 'no' }, { status })));
    rerender({ ...initialProps, enabled: true });
    await settle(SILENCE_MS + LAST_RETRY_MS);
    window.dispatchEvent(new Event('online'));
    await settle(LAST_RETRY_MS);
    expect(result.current.status).toBe('refused');
    expect(server.requests).toHaveLength(1);
    // Aborting the request would take the body with it.
    expect(server.requests[0]?.signal.aborted).toBe(false);
    await expect(result.current.refusal?.json()).resolves.toEqual({ code: 'no' });

    server.answerWith('stream');
    act(() => result.current.reconnect());
    await settle();
    expect(result.current).toMatchObject({ status: 'open', refusal: null });
  });

  it('stops at an answer without content', async () => {
    const { server, initialProps, rerender, result } = start({ enabled: false });
    server.answerWith(() => Promise.resolve(new Response(null, { status: 204 })));
    rerender({ ...initialProps, enabled: true });
    await settle(LAST_RETRY_MS);
    expect(result.current.status).toBe('refused');
    expect(server.requests).toHaveLength(1);
  });

  it('tries again after a page in place of a stream', async () => {
    const { server, initialProps, rerender, result } = start({ enabled: false });
    server.answerWith(() =>
      Promise.resolve(new Response('<html>', { headers: { 'Content-Type': 'text/html' } })),
    );
    rerender({ ...initialProps, enabled: true });
    await settle();
    expect(result.current.status).toBe('reconnecting');
    server.answerWith('stream');
    await settle(FIRST_RETRY_MS);
    expect(result.current.status).toBe('open');
  });

  it.each([408, 429, 500, 503])('tries again after %i', async (status) => {
    const { server, initialProps, rerender, result } = start({ enabled: false });
    server.answerWith(() => Promise.resolve(new Response('busy', { status })));
    rerender({ ...initialProps, enabled: true });
    await settle();
    expect(result.current.status).toBe('reconnecting');
    server.answerWith('stream');
    await settle(FIRST_RETRY_MS);
    expect(result.current.status).toBe('open');
  });

  it.each([
    ['no answer', new TypeError('unreachable')],
    // A client that aborts its requests while the user is asked about leaving.
    ['an abort that is not its own', new DOMException('leaving', 'AbortError')],
  ])('tries again after %s', async (_, reason) => {
    const { server, initialProps, rerender, result } = start({ enabled: false });
    server.answerWith(() => Promise.reject(reason));
    rerender({ ...initialProps, enabled: true });
    await settle();
    expect(result.current.status).toBe('reconnecting');
    server.answerWith('stream');
    await settle(FIRST_RETRY_MS);
    expect(result.current.status).toBe('open');
  });

  it('closes in the commit that disables it, before passive effects run', async () => {
    const server = daemon();
    let abortedAtCommit: boolean | undefined;
    const { rerender } = renderHook(
      ({ enabled }) => {
        useEventStream({ url: '/events', open: server.open, enabled, onEvent: () => {} });
        useLayoutEffect(() => {
          if (!enabled) abortedAtCommit = server.requests[0]?.signal.aborted;
        }, [enabled]);
      },
      { initialProps: { enabled: true } },
    );
    await settle();
    rerender({ enabled: false });
    expect(abortedAtCommit).toBe(true);
  });

  it('hands an event to a store that has signed out but not yet rendered, and none after', async () => {
    const server = daemon();
    let signedIn = true;
    const listeners = new Set<() => void>();
    const seenSignedIn: boolean[] = [];
    renderHook(() => {
      const enabled = useSyncExternalStore(
        (changed) => {
          listeners.add(changed);
          return () => listeners.delete(changed);
        },
        () => signedIn,
      );
      useEventStream({
        url: '/events',
        open: server.open,
        enabled,
        onEvent: () => seenSignedIn.push(signedIn),
      });
    });
    await settle();
    signedIn = false;
    server.send('data: before the commit\n\n');
    await settle();
    expect(seenSignedIn).toEqual([false]);

    act(() => {
      for (const changed of listeners) changed();
    });
    expect(server.requests[0]?.signal.aborted).toBe(true);
    await settle(LAST_RETRY_MS);
    expect(seenSignedIn).toEqual([false]);
    expect(server.requests).toHaveLength(1);
  });

  describe('when the computer or the network comes back', () => {
    async function waitingLong() {
      const hook = start();
      hook.server.answerWith(() => Promise.reject(new TypeError('unreachable')));
      await settle();
      hook.server.end();
      await settle(60_000);
      hook.server.answerWith('stream');
      return hook;
    }

    it.each([
      ['the page comes into view', () => show('visible'), 0],
      ['the page is restored', () => window.dispatchEvent(new Event('pageshow')), 0],
      // Every tab hears this one, so they spread over a second.
      ['the network returns', () => window.dispatchEvent(new Event('online')), FIRST_RETRY_MS],
    ])('does not wait on when %s', async (_, happens, within) => {
      const { result } = await waitingLong();
      expect(result.current.status).toBe('reconnecting');
      act(() => {
        happens();
      });
      await settle(within);
      expect(result.current.status).toBe('open');
    });

    it('leaves a hidden page to its own wait', async () => {
      const { server } = await waitingLong();
      const asked = server.requests.length;
      act(() => show('hidden'));
      await settle();
      expect(server.requests).toHaveLength(asked);
    });

    it('also replaces a silent stream while the page is hidden', async () => {
      const { server, result } = start();
      await settle();
      act(() => show('hidden'));
      await settle(SILENCE_MS + FIRST_RETRY_MS);
      expect(server.requests).toHaveLength(2);
      expect(result.current.status).toBe('open');
    });

    it('replaces a stream that slept, and keeps one that is alive', async () => {
      const { server, result } = start();
      await settle();
      act(() => show('visible'));
      await settle();
      expect(server.requests).toHaveLength(1);

      // Timers stand still during sleep; only the clock has moved.
      vi.setSystemTime(Date.now() + SILENCE_MS + 1);
      act(() => show('visible'));
      expect(result.current.status).toBe('reconnecting');
      await settle();
      expect(server.requests).toHaveLength(2);
      expect(result.current.status).toBe('open');
    });
  });

  it.each(['reportError', 'console.error'])(
    'reports a handler that throws through %s and keeps the stream',
    async (through) => {
      const reported = vi.fn();
      vi.stubGlobal('reportError', through === 'reportError' ? reported : undefined);
      if (through === 'console.error') vi.spyOn(console, 'error').mockImplementation(reported);
      const fault = new Error('handler');
      const onEvent = vi.fn(() => {
        throw fault;
      });
      const { server, result } = start({ onEvent });
      await settle();
      server.send('data: a\n\ndata: b\n\n');
      await settle();
      expect(onEvent).toHaveBeenCalledTimes(2);
      expect(reported).toHaveBeenCalledWith(fault);
      expect(result.current.status).toBe('open');
    },
  );

  it('closes on unmount and listens to nothing afterwards', async () => {
    const { server, unmount } = start();
    await settle();
    unmount();
    expect(server.requests[0]?.signal.aborted).toBe(true);
    window.dispatchEvent(new Event('online'));
    await settle(SILENCE_MS + LAST_RETRY_MS);
    expect(server.requests).toHaveLength(1);
    expect(vi.getTimerCount()).toBe(0);
  });
});
