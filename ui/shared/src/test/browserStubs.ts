/**
 * The browser APIs jsdom lacks, as one install for a product's Vitest setup.
 *
 * Every stub is a plain class or function assigned to the global, never a
 * `vi.fn()`: a suite that calls `vi.restoreAllMocks()` or `vi.unstubAllGlobals()`
 * after each test would otherwise lose them after the first test.
 *
 * matchMedia is controllable per query. A stub that always answered "no" would
 * make the tests of anything that reacts to the OS colour scheme pass for the
 * wrong reason, so `setMediaMatches` flips an answer and notifies the listeners
 * registered for that query, as a real browser does.
 */
type MediaListener = (event: MediaQueryListEvent) => void;

const DARK_QUERY = '(prefers-color-scheme: dark)';

const matching = new Map<string, boolean>();
const mediaListeners = new Map<string, Set<MediaListener>>();

function listenersFor(query: string): Set<MediaListener> {
  let set = mediaListeners.get(query);
  if (!set) {
    set = new Set();
    mediaListeners.set(query, set);
  }
  return set;
}

/** Sets what the stubbed browser answers for one media query, notifying its listeners. */
export function setMediaMatches(query: string, matches: boolean): void {
  matching.set(query, matches);
  for (const listener of listenersFor(query)) {
    listener({ matches, media: query } as MediaQueryListEvent);
  }
}

/** Sets the colour scheme the stubbed OS reports. */
export function setSystemColorScheme(scheme: 'light' | 'dark'): void {
  setMediaMatches(DARK_QUERY, scheme === 'dark');
}

function matchMedia(query: string): MediaQueryList {
  return {
    get matches() {
      return matching.get(query) ?? false;
    },
    media: query,
    onchange: null,
    addEventListener: (_type: string, listener: MediaListener) => {
      listenersFor(query).add(listener);
    },
    removeEventListener: (_type: string, listener: MediaListener) => {
      listenersFor(query).delete(listener);
    },
    addListener: (listener: MediaListener) => {
      listenersFor(query).add(listener);
    },
    removeListener: (listener: MediaListener) => {
      listenersFor(query).delete(listener);
    },
    dispatchEvent: () => false,
  } as MediaQueryList;
}

/** Never reports a size: jsdom has no layout to report. */
export class ResizeObserverStub implements ResizeObserver {
  readonly callback: ResizeObserverCallback;

  constructor(callback: ResizeObserverCallback) {
    this.callback = callback;
  }

  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
}

/** Never reports an intersection. */
export class IntersectionObserverStub implements IntersectionObserver {
  readonly callback: IntersectionObserverCallback;
  readonly root = null;
  readonly rootMargin = '';
  readonly scrollMargin = '';
  readonly thresholds: readonly number[] = [];

  constructor(callback: IntersectionObserverCallback) {
    this.callback = callback;
  }

  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
  takeRecords(): IntersectionObserverEntry[] {
    return [];
  }
}

/**
 * An open stream that never delivers. A suite asserting on events stubs it
 * further. It extends EventTarget, whose untyped listeners EventSource's
 * MessageEvent overloads refuse, so it is installed through a cast.
 */
export class EventSourceStub extends EventTarget {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSED = 2;
  readonly CONNECTING = 0;
  readonly OPEN = 1;
  readonly CLOSED = 2;
  readonly url: string;
  readonly withCredentials: boolean;
  readyState: number = EventSourceStub.OPEN;
  onerror: ((event: Event) => void) | null = null;
  onmessage: ((event: MessageEvent) => void) | null = null;
  onopen: ((event: Event) => void) | null = null;

  constructor(url: string | URL, init?: EventSourceInit) {
    super();
    this.url = String(url);
    this.withCredentials = init?.withCredentials ?? false;
  }

  close(): void {
    this.readyState = EventSourceStub.CLOSED;
  }
}

/** Storage held in memory, for jsdom builds whose localStorage is missing or shared. */
export class MemoryStorage implements Storage {
  readonly #store = new Map<string, string>();

  get length(): number {
    return this.#store.size;
  }

  clear(): void {
    this.#store.clear();
  }

  getItem(key: string): string | null {
    return this.#store.get(key) ?? null;
  }

  key(index: number): string | null {
    return [...this.#store.keys()][index] ?? null;
  }

  removeItem(key: string): void {
    this.#store.delete(key);
  }

  setItem(key: string, value: string): void {
    this.#store.set(key, String(value));
  }
}

/**
 * Installs matchMedia (every query answering false), ResizeObserver,
 * IntersectionObserver, EventSource and Element.scrollIntoView, and makes
 * canvas getContext answer null. jsdom's own getContext logs "not implemented"
 * on every call; null is what a browser without the context returns, and what
 * axe-core and chart code already handle.
 */
export function installBrowserStubs(): void {
  matching.clear();
  mediaListeners.clear();
  window.matchMedia = matchMedia;
  globalThis.ResizeObserver = ResizeObserverStub;
  globalThis.IntersectionObserver = IntersectionObserverStub;
  globalThis.EventSource = EventSourceStub as unknown as typeof EventSource;
  Element.prototype.scrollIntoView = () => {};
  HTMLCanvasElement.prototype.getContext = (() =>
    null) as typeof HTMLCanvasElement.prototype.getContext;
}

/** Replaces window.localStorage with a fresh MemoryStorage and returns it. */
export function installMemoryStorage(): MemoryStorage {
  const storage = new MemoryStorage();
  for (const target of [window, globalThis]) {
    Object.defineProperty(target, 'localStorage', { configurable: true, value: storage });
  }
  return storage;
}
