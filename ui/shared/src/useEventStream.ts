import { useCallback, useEffect, useRef, useState } from 'react';
import {
  connectEventStream,
  type EventStreamConnection,
  type StreamEvent,
  type StreamStatus,
} from './eventStream.js';

export type { StreamEvent, StreamStatus } from './eventStream.js';

export interface EventStreamOptions {
  /** A new address closes the stream and opens the other one. */
  url: string;
  /**
   * Makes the request with the product's own client, which renews the session
   * and signs out as for any other request. Resolve with the Response whatever
   * its status; the request must end when `signal` aborts.
   */
  open: (url: string, signal: AbortSignal) => Promise<Response>;
  /** False while signed out or unlicensed: nothing is sent, and an open stream closes. */
  enabled?: boolean;
  onEvent: (event: StreamEvent) => void;
  /**
   * Each time a connection stands; `again` from the second on. Events sent in
   * between are lost, so load the current state here.
   */
  onConnect?: (again: boolean) => void;
}

export interface EventStream {
  status: StreamStatus;
  /** What the daemon answered while `status` is `refused`; the body is unread. */
  refusal: Response | null;
  /** Tries now, also after a refusal. */
  reconnect: () => void;
}

interface StreamState {
  status: StreamStatus;
  refusal: Response | null;
}

const idle: StreamState = { status: 'idle', refusal: null };

/** Keeps one server-sent event stream open while `enabled`. */
export function useEventStream(options: EventStreamOptions): EventStream {
  const { url, enabled = true } = options;
  const [state, setState] = useState<StreamState>(idle);
  const latest = useRef(options);
  const connection = useRef<EventStreamConnection | null>(null);

  useEffect(() => {
    latest.current = options;
  });

  useEffect(() => {
    if (!enabled) return;
    const current = connectEventStream({
      open: (signal) => latest.current.open(url, signal),
      onStatus: (status, refusal) => setState({ status, refusal }),
      onConnect: (again) => latest.current.onConnect?.(again),
      onEvent: (event) => latest.current.onEvent(event),
    });
    connection.current = current;
    return () => {
      current.close();
      connection.current = null;
      setState(idle);
    };
  }, [url, enabled]);

  const reconnect = useCallback(() => connection.current?.reconnect(), []);
  return { ...state, reconnect };
}
