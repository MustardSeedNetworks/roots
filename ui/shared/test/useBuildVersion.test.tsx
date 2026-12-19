import { cleanup, renderHook, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  DEV_BUILD,
  parseBuildVersion,
  requestVersion,
  UNKNOWN_BUILD,
  useBuildVersion,
  type VersionRequest,
} from '../src/useBuildVersion.js';

const BUILD = { version: '1.2.3', commit: 'abc', buildTime: 't', uiBuildHash: 'h' };

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe('parseBuildVersion', () => {
  it('reads the contract body and falls back to dev for anything else', () => {
    expect(parseBuildVersion(JSON.stringify(BUILD))).toEqual(BUILD);
    expect(parseBuildVersion('<!doctype html>')).toBe(DEV_BUILD);
    expect(parseBuildVersion('null')).toBe(DEV_BUILD);
    expect(parseBuildVersion(JSON.stringify({ ...BUILD, commit: 7 }))).toBe(DEV_BUILD);
  });
});

describe('useBuildVersion', () => {
  it('starts at dev and shows what the daemon serves', async () => {
    const request: VersionRequest = async () => new Response(JSON.stringify(BUILD));
    const { result } = renderHook(() => useBuildVersion(request));
    expect(result.current).toBe(DEV_BUILD);
    await waitFor(() => expect(result.current).toEqual(BUILD));
  });

  it('reads unknown on a refusal or no answer', async () => {
    const refused: VersionRequest = async () => new Response('', { status: 503 });
    const refusedHook = renderHook(() => useBuildVersion(refused));
    await waitFor(() => expect(refusedHook.result.current).toBe(UNKNOWN_BUILD));

    const unanswered: VersionRequest = () => Promise.reject(new TypeError('offline'));
    const unansweredHook = renderHook(() => useBuildVersion(unanswered));
    await waitFor(() => expect(unansweredHook.result.current).toBe(UNKNOWN_BUILD));
  });

  it('drops an answer that arrives after unmount', async () => {
    let answer: (response: Response) => void = () => undefined;
    let fail: (error: Error) => void = () => undefined;
    const late: VersionRequest = () =>
      new Promise((resolve, reject) => {
        answer = resolve;
        fail = reject;
      });
    const first = renderHook(() => useBuildVersion(late));
    first.unmount();
    answer(new Response(JSON.stringify(BUILD)));
    const second = renderHook(() => useBuildVersion(late));
    second.unmount();
    fail(new Error('aborted'));
    await Promise.resolve();
    expect(first.result.current).toBe(DEV_BUILD);
    expect(second.result.current).toBe(DEV_BUILD);
  });

  it('asks /__version by default', async () => {
    const fetch = vi.fn(async () => new Response(JSON.stringify(BUILD)));
    vi.stubGlobal('fetch', fetch);
    const { signal } = new AbortController();
    await requestVersion(signal);
    expect(fetch).toHaveBeenCalledWith('/__version', {
      cache: 'no-store',
      headers: { Accept: 'application/json' },
      signal,
    });
    const { result } = renderHook(() => useBuildVersion());
    await waitFor(() => expect(result.current).toEqual(BUILD));
  });
});
