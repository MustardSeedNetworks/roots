// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import type { ApiError } from '../../src/errors.js';
import { AuthGate, useAuthGate } from '../../src/signin/AuthGate.js';
import type { AuthGateAdapter, GateState } from '../../src/signin/adapter.js';

const copy = { checking: 'Checking…', unreachable: 'Cannot reach the daemon.', retry: 'Retry' };
const ids = { checking: 'checking', unreachable: 'unreachable', retry: 'retry' };

function makeAdapter(probe: AuthGateAdapter['probe']): AuthGateAdapter {
  return { probe, copy, testIds: ids };
}

function SignOut() {
  const { recheck } = useAuthGate();
  return (
    <button type="button" onClick={recheck}>
      Sign out
    </button>
  );
}

function renderGate(adapter: AuthGateAdapter) {
  return render(
    <AuthGate
      adapter={adapter}
      renderSetup={(recheck) => (
        <button type="button" onClick={recheck}>
          Finish setup
        </button>
      )}
      renderSignedOut={(view, nav) => (
        <div>
          <p data-testid="view">{view}</p>
          <button type="button" onClick={() => nav.show('file-recovery')}>
            Forgot
          </button>
          <button type="button" onClick={nav.recheck}>
            Signed in
          </button>
        </div>
      )}
    >
      <SignOut />
    </AuthGate>,
  );
}

afterEach(cleanup);

describe('AuthGate', () => {
  test('walks setup, sign-in, recovery navigation, the app and sign-out', async () => {
    const states: GateState[] = ['setup', 'signed-out', 'signed-in', 'signed-out'];
    const probe = vi.fn(() => Promise.resolve(states.shift() ?? 'signed-in'));
    renderGate(makeAdapter(probe));
    expect(screen.getByTestId(ids.checking).textContent).toContain(copy.checking);
    fireEvent.click(await screen.findByText('Finish setup'));
    expect((await screen.findByTestId('view')).textContent).toBe('sign-in');
    fireEvent.click(screen.getByText('Forgot'));
    expect(screen.getByTestId('view').textContent).toBe('file-recovery');
    fireEvent.click(screen.getByText('Signed in'));
    fireEvent.click(await screen.findByText('Sign out'));
    expect((await screen.findByTestId('view')).textContent).toBe('sign-in');
    expect(probe).toHaveBeenCalledTimes(4);
    expect(probe).toHaveBeenCalledWith(expect.any(AbortSignal));
  });

  test('an unreachable daemon offers a retry; an aborted probe shows nothing new', async () => {
    const unreachable: ApiError = { code: 'network', message: 'down' };
    const aborted: ApiError = { code: 'aborted', message: 'gone' };
    const probe = vi.fn().mockRejectedValueOnce(unreachable).mockRejectedValueOnce(aborted);
    renderGate(makeAdapter(probe));
    expect((await screen.findByTestId(ids.unreachable)).textContent).toBe(copy.unreachable);
    fireEvent.click(screen.getByTestId(ids.retry));
    await vi.waitFor(() => expect(probe).toHaveBeenCalledTimes(2));
    expect(screen.getByTestId(ids.checking)).toBeTruthy();
  });

  test('useAuthGate outside a gate is a programming error', () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    expect(() => render(<SignOut />)).toThrow('useAuthGate must be used inside an AuthGate');
  });
});
