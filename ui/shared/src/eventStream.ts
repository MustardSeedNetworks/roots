/**
 * Reads a server-sent event stream with fetch and keeps it open.
 *
 * Not EventSource: that gives up for good on any status but 200 and does not
 * show the page the status, so a stream that reconnects after the access token
 * ran out ends with a 401 nobody can answer. Here the product's own client
 * makes the request, and renews the session as it does for any other.
 */

export interface StreamEvent {
  /** The `event:` name; `message` when the server gave none. */
  type: string;
  data: string;
}

/** Longest event kept, in characters. A longer one is a broken stream, not data. */
export const MAX_EVENT_LENGTH = 16 * 1024 * 1024;
/** Three of the 30 s keep-alives the daemons send. */
export const SILENCE_MS = 90_000;
export const FIRST_RETRY_MS = 1_000;
export const LAST_RETRY_MS = 30_000;
/** A connection that lasted this long was a good one: the next wait is short again. */
export const SETTLED_MS = 10_000;

/**
 * Splits text into events, whatever the chunks are. `id:` and `retry:` are
 * ignored: no daemon resumes from an id or sets a delay.
 */
export function eventParser(
  onEvent: (event: StreamEvent) => void,
  maxLength: number = MAX_EVENT_LENGTH,
): (text: string) => void {
  let line = '';
  let type = '';
  let data: string[] = [];
  let length = 0;
  let afterReturn = false;

  const endLine = (): void => {
    if (line === '') {
      const event = { type: type || 'message', data: data.join('\n') };
      const complete = data.length > 0;
      type = '';
      data = [];
      length = 0;
      if (complete) onEvent(event);
      return;
    }
    const colon = line.indexOf(':');
    const field = colon < 0 ? line : line.slice(0, colon);
    // The grammar strips one space after the colon; any other belongs to the value.
    const value = colon < 0 ? '' : line.slice(colon + 1).replace(/^ /, '');
    if (field === 'event') type = value;
    if (field === 'data') {
      data.push(value);
      length += value.length;
    }
  };

  return (text) => {
    if (text === '') return;
    // A CRLF can arrive in two chunks; its second half ends no line of its own.
    const rest = afterReturn && text.startsWith('\n') ? text.slice(1) : text;
    afterReturn = text.endsWith('\r');
    const [first = '', ...others] = rest.split(/\r\n|\r|\n/);
    line += first;
    for (const next of others) {
      endLine();
      line = next;
    }
    if (length + line.length > maxLength) {
      throw new Error(`An event is longer than ${maxLength} characters`);
    }
  };
}

export type StreamStatus =
  /** Not enabled: no request is made. */
  | 'idle'
  | 'connecting'
  | 'open'
  /** Lost or failed; it tries again by itself. */
  | 'reconnecting'
  /** The daemon said no for good; only `reconnect` tries again. */
  | 'refused';

export interface EventStreamHandlers {
  /** Makes the request. It must end when `signal` aborts. */
  open: (signal: AbortSignal) => Promise<Response>;
  onStatus: (status: StreamStatus, refusal: Response | null) => void;
  /** Each time a connection stands, before its events. */
  onConnect: (again: boolean) => void;
  onEvent: (event: StreamEvent) => void;
}

export interface EventStreamConnection {
  /** Drops what there is and connects now. */
  reconnect: () => void;
  close: () => void;
}

/**
 * An answer a later try will not change: no content, or a 4xx other than those
 * for a busy daemon. A page in place of a stream often comes from a proxy or a
 * captive portal, and passes.
 */
function isFinal({ status }: Response): boolean {
  return status === 204 || (status >= 400 && status < 500 && ![408, 425, 429].includes(status));
}

function isStream(response: Response): boolean {
  return (response.headers.get('Content-Type') ?? '').startsWith('text/event-stream');
}

export function connectEventStream(handlers: EventStreamHandlers): EventStreamConnection {
  let attempt = new AbortController();
  let waiting: ReturnType<typeof setTimeout> | undefined;
  let silence: ReturnType<typeof setTimeout> | undefined;
  let heardAt = 0;
  let openedAt: number | undefined;
  let failures = 0;
  let connectedBefore = false;
  let refused = false;

  const rest = (): void => {
    clearTimeout(waiting);
    clearTimeout(silence);
    waiting = undefined;
  };

  const stop = (): void => {
    rest();
    attempt.abort();
  };

  const retry = (): void => {
    stop();
    handlers.onStatus('reconnecting', null);
    if (openedAt !== undefined && Date.now() - openedAt >= SETTLED_MS) failures = 0;
    openedAt = undefined;
    const longest = Math.min(FIRST_RETRY_MS * 2 ** failures, LAST_RETRY_MS);
    failures += 1;
    // Between half and all of it, so that several tabs do not come back at once.
    waiting = setTimeout(connect, longest * (0.5 + Math.random() / 2));
  };

  const heard = (): void => {
    heardAt = Date.now();
    clearTimeout(silence);
    silence = setTimeout(retry, SILENCE_MS);
  };

  /** A handler's own fault is reported and does not cost the connection. */
  const tell = (handler: () => void): void => {
    try {
      handler();
    } catch (error) {
      if (typeof reportError === 'function') reportError(error);
      else console.error(error);
    }
  };

  async function read(signal: AbortSignal): Promise<void> {
    const response = await handlers.open(signal);
    if (signal.aborted) {
      await response.body?.cancel();
      return;
    }
    if (isFinal(response)) {
      // Not aborted: the product may still read why.
      rest();
      refused = true;
      handlers.onStatus('refused', response);
      return;
    }
    if (!response.ok || !response.body || !isStream(response)) {
      await response.body?.cancel();
      throw new Error(`No event stream: HTTP ${response.status}`);
    }
    openedAt = Date.now();
    heard();
    handlers.onStatus('open', null);
    const again = connectedBefore;
    connectedBefore = true;
    tell(() => handlers.onConnect(again));

    const parse = eventParser((event) => {
      // The handler of an earlier event may have replaced the connection.
      if (!signal.aborted) tell(() => handlers.onEvent(event));
    });
    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    for (;;) {
      const { done, value } = await reader.read();
      if (signal.aborted || done) return;
      heard();
      parse(decoder.decode(value, { stream: true }));
    }
  }

  function connect(): void {
    stop();
    attempt = new AbortController();
    openedAt = undefined;
    refused = false;
    const { signal } = attempt;
    // Covers a request that gets no answer, too.
    heard();
    const ended = (): void => {
      if (!signal.aborted && !refused) retry();
    };
    read(signal).then(ended, ended);
  }

  /** The computer woke, the network returned or the page came back into view. */
  const wake = (spread: number): void => {
    if (refused || document.visibilityState === 'hidden') return;
    // Timers stand still while the computer sleeps, so the clock decides.
    const silent = Date.now() - heardAt > SILENCE_MS;
    if (waiting === undefined && !silent) return;
    stop();
    handlers.onStatus('reconnecting', null);
    waiting = setTimeout(connect, Math.random() * spread);
  };
  const onOnline = (): void => wake(FIRST_RETRY_MS);
  const onVisible = (): void => wake(0);

  window.addEventListener('online', onOnline);
  window.addEventListener('pageshow', onVisible);
  document.addEventListener('visibilitychange', onVisible);
  handlers.onStatus('connecting', null);
  connect();

  return {
    reconnect: () => {
      failures = 0;
      handlers.onStatus(connectedBefore ? 'reconnecting' : 'connecting', null);
      connect();
    },
    close: () => {
      stop();
      window.removeEventListener('online', onOnline);
      window.removeEventListener('pageshow', onVisible);
      document.removeEventListener('visibilitychange', onVisible);
    },
  };
}
