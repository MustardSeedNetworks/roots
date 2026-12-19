import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  EventSourceStub,
  IntersectionObserverStub,
  installBrowserStubs,
  installMemoryStorage,
  MemoryStorage,
  ResizeObserverStub,
  setMediaMatches,
  setSystemColorScheme,
} from '../src/test/browserStubs.js';

installBrowserStubs();

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('installBrowserStubs', () => {
  it('survives restoreAllMocks and unstubAllGlobals', () => {
    expect(globalThis.ResizeObserver).toBe(ResizeObserverStub);
    expect(globalThis.IntersectionObserver).toBe(IntersectionObserverStub);
    expect(globalThis.EventSource).toBe(EventSourceStub);
    expect(document.createElement('canvas').getContext('2d')).toBeNull();
    expect(() => document.body.scrollIntoView()).not.toThrow();
  });

  it('answers media queries false until told otherwise, and notifies listeners', () => {
    const dark = window.matchMedia('(prefers-color-scheme: dark)');
    const legacy = window.matchMedia('(prefers-color-scheme: dark)');
    expect(dark.matches).toBe(false);
    expect(dark.media).toBe('(prefers-color-scheme: dark)');
    const seen: boolean[] = [];
    const listener = (event: MediaQueryListEvent) => seen.push(event.matches);
    const legacyListener = vi.fn();
    dark.addEventListener('change', listener);
    legacy.addListener(legacyListener);
    setSystemColorScheme('dark');
    expect(dark.matches).toBe(true);
    dark.removeEventListener('change', listener);
    legacy.removeListener(legacyListener);
    setSystemColorScheme('light');
    expect(seen).toEqual([true]);
    expect(legacyListener).toHaveBeenCalledTimes(1);
    expect(dark.dispatchEvent(new Event('change'))).toBe(false);
  });

  it('keeps answers per query and resets on reinstall', () => {
    setMediaMatches('(prefers-reduced-motion: reduce)', true);
    expect(window.matchMedia('(prefers-reduced-motion: reduce)').matches).toBe(true);
    expect(window.matchMedia('(prefers-color-scheme: dark)').matches).toBe(false);
    installBrowserStubs();
    expect(window.matchMedia('(prefers-reduced-motion: reduce)').matches).toBe(false);
  });
});

describe('observer stubs', () => {
  it('keep their callback and never report', () => {
    const resize = vi.fn();
    const observer = new ResizeObserver(resize);
    observer.observe(document.body);
    observer.unobserve(document.body);
    observer.disconnect();
    expect((observer as ResizeObserverStub).callback).toBe(resize);
    const intersect = vi.fn();
    const io = new IntersectionObserver(intersect);
    io.observe(document.body);
    io.unobserve(document.body);
    io.disconnect();
    expect(io.takeRecords()).toEqual([]);
    expect([io.root, io.rootMargin, io.thresholds]).toEqual([null, '', []]);
    expect((io as IntersectionObserverStub).callback).toBe(intersect);
    expect(resize).not.toHaveBeenCalled();
    expect(intersect).not.toHaveBeenCalled();
  });
});

describe('EventSourceStub', () => {
  it('opens, takes listeners and closes', () => {
    const source = new EventSource(new URL('http://localhost/api/v1/events'), {
      withCredentials: true,
    });
    expect([source.url, source.withCredentials, source.readyState]).toEqual([
      'http://localhost/api/v1/events',
      true,
      EventSource.OPEN,
    ]);
    const onMessage = vi.fn();
    source.addEventListener('message', onMessage);
    source.dispatchEvent(new MessageEvent('message', { data: 'x' }));
    expect(onMessage).toHaveBeenCalledTimes(1);
    source.close();
    expect(source.readyState).toBe(source.CLOSED);
    expect(new EventSource('/e').withCredentials).toBe(false);
  });
});

describe('MemoryStorage', () => {
  it('behaves as Storage', () => {
    const storage = new MemoryStorage();
    storage.setItem('a', '1');
    storage.setItem('b', '2');
    expect([storage.length, storage.getItem('a'), storage.getItem('z')]).toEqual([2, '1', null]);
    expect([storage.key(1), storage.key(5)]).toEqual(['b', null]);
    storage.removeItem('a');
    expect(storage.length).toBe(1);
    storage.clear();
    expect(storage.length).toBe(0);
  });

  it('installs a fresh store on window and globalThis', () => {
    const storage = installMemoryStorage();
    window.localStorage.setItem('k', 'v');
    expect(storage.getItem('k')).toBe('v');
    expect(globalThis.localStorage).toBe(storage);
    expect(installMemoryStorage().getItem('k')).toBeNull();
  });
});
