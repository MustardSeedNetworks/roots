import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { useActionError } from '../src/useActionError.js';

afterEach(cleanup);

const failure = { message: 'Could not save.', hint: 'Check the path.', requestId: 'req-1' };

const normalise = (e: unknown) => ({ message: `normalised: ${(e as Error).message}` });

function setup(initial: readonly unknown[]) {
  return renderHook(({ inputs }) => useActionError(inputs, { normalise }), {
    initialProps: { inputs: initial },
  });
}

describe('useActionError', () => {
  it('starts empty', () => {
    const { result } = setup(['a']);
    expect(result.current.error).toBeNull();
  });

  it('keeps the error across re-renders while the inputs are equal', () => {
    const { result, rerender } = setup(['a', 1]);
    act(() => result.current.setError(failure));
    expect(result.current.error).toEqual(failure);
    rerender({ inputs: ['a', 1] });
    rerender({ inputs: ['a', 1] });
    expect(result.current.error).toEqual(failure);
  });

  it('clears when any input changes', () => {
    const { result, rerender } = setup(['a', 1]);
    act(() => result.current.setError(failure));
    rerender({ inputs: ['a', 2] });
    expect(result.current.error).toBeNull();
  });

  it('does not bring the error back when the inputs change back', () => {
    const { result, rerender } = setup(['a']);
    act(() => result.current.setError(failure));
    rerender({ inputs: ['b'] });
    rerender({ inputs: ['a'] });
    expect(result.current.error).toBeNull();
  });

  it('clears when the number of inputs changes', () => {
    const { result, rerender } = setup(['a']);
    act(() => result.current.setError(failure));
    rerender({ inputs: ['a', 'b'] });
    expect(result.current.error).toBeNull();
  });

  it('compares inputs by identity, so a new object is a change', () => {
    const { result, rerender } = setup([{ path: '/a' }]);
    act(() => result.current.setError(failure));
    rerender({ inputs: [{ path: '/a' }] });
    expect(result.current.error).toBeNull();
  });

  it('clear() removes the error', () => {
    const { result } = setup(['a']);
    act(() => result.current.setError(failure));
    act(() => result.current.clear());
    expect(result.current.error).toBeNull();
  });

  it('run() returns the value and leaves no error', async () => {
    const { result } = setup(['a']);
    let outcome: unknown;
    await act(async () => {
      outcome = await result.current.run(() => Promise.resolve(42));
    });
    expect(outcome).toEqual({ ok: true, value: 42 });
    expect(result.current.error).toBeNull();
  });

  it('run() clears a previous error before the action settles', async () => {
    const { result } = setup(['a']);
    act(() => result.current.setError(failure));
    let release: () => void = () => undefined;
    let pending: Promise<unknown> = Promise.resolve();
    act(() => {
      pending = result.current.run(
        () =>
          new Promise<void>((resolve) => {
            release = resolve;
          }),
      );
    });
    expect(result.current.error).toBeNull();
    await act(async () => {
      release();
      await pending;
    });
  });

  it('run() stores the normalised error and reports it instead of throwing', async () => {
    const { result } = setup(['a']);
    let outcome: unknown;
    await act(async () => {
      outcome = await result.current.run(() => Promise.reject(new Error('boom')));
    });
    expect(outcome).toEqual({ ok: false, error: { message: 'normalised: boom' } });
    expect(result.current.error).toEqual({ message: 'normalised: boom' });
  });

  it('run() also catches a synchronous throw', async () => {
    const { result } = setup(['a']);
    await act(async () => {
      await result.current.run(() => {
        throw new Error('sync boom');
      });
    });
    expect(result.current.error?.message).toBe('normalised: sync boom');
  });

  it('hides an error whose action finished after the inputs had changed', async () => {
    const { result, rerender } = setup(['a']);
    let fail: (e: Error) => void = () => undefined;
    let pending: Promise<unknown> = Promise.resolve();
    act(() => {
      pending = result.current.run(
        () =>
          new Promise<void>((_, reject) => {
            fail = reject;
          }),
      );
    });
    rerender({ inputs: ['b'] });
    await act(async () => {
      fail(new Error('late'));
      await pending;
    });
    expect(result.current.error).toBeNull();
  });
});
