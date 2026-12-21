// @vitest-environment jsdom
import { expectNoAxeViolations } from '@mustardseednetworks/ui-shared/test/a11y';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import type { ApiError } from '../../src/errors.js';
import type { RecoveryStatus } from '../../src/firstrun.js';
import type {
  FileRecoveryAdapter,
  FileRecoveryCopy,
  FileRecoveryTestIds,
} from '../../src/signin/adapter.js';
import { FileRecovery, RECOVERY_POLL_MS } from '../../src/signin/FileRecovery.js';

const copy: FileRecoveryCopy = {
  title: 'Reset your password',
  intro: 'Recovery clears second factors and ends every session.',
  triggerStep: { posix: 'In a terminal on the host:', 'powershell-admin': 'In admin PowerShell:' },
  tokenStep: { posix: 'Then read the token:', 'powershell-admin': 'Then read the token (PS):' },
  copy: 'Copy',
  copied: 'Copied',
  expires: (at) => `Expires ${at.toISOString()}`,
  token: 'Recovery token',
  password: 'New password',
  passwordHint: 'Let your password manager suggest one.',
  submit: 'Save password',
  required: 'Required',
  tokenInvalid: 'That token is wrong or expired.',
  done: 'Password saved.',
  signIn: 'Sign in',
  cancel: 'Back to sign in',
  usePasskey: 'Use a passkey instead',
  statusFailed: 'Cannot read recovery status; still trying.',
  rateLimited: (s) => (s === undefined ? 'Too many attempts.' : `Wait ${String(s)}s.`),
};

const ids: FileRecoveryTestIds = {
  page: 'page',
  heading: 'heading',
  triggerStep: 'trigger',
  triggerCopy: 'triggerCopy',
  tokenStep: 'tokenStep',
  tokenCopy: 'tokenCopy',
  expires: 'expires',
  tokenInput: 'token',
  passwordInput: 'password',
  submit: 'submit',
  cancel: 'cancel',
  usePasskey: 'usePasskey',
  statusError: 'statusError',
  error: 'error',
  done: 'done',
  signIn: 'signIn',
};

const idle: RecoveryStatus = {
  active: false,
  triggerStep: {
    file: '/var/lib/x/recover',
    command: 'sudo touch /var/lib/x/recover',
    shell: 'posix',
  },
};
const active: RecoveryStatus = {
  active: true,
  tokenStep: { file: '/var/lib/x/token', command: 'Get-Content token', shell: 'powershell-admin' },
  expiresAt: '2999-01-01T00:00:00.000Z',
};

function apiError(fields: Partial<ApiError> & Pick<ApiError, 'code'>): ApiError {
  return { message: 'Server said no.', ...fields };
}

function makeAdapter(overrides: Partial<FileRecoveryAdapter> = {}): FileRecoveryAdapter {
  return {
    status: vi.fn(() => Promise.resolve(active)),
    complete: vi.fn(() => Promise.resolve()),
    copy,
    testIds: ids,
    ...overrides,
  };
}

function fill(token = ' tok ', password = 'new horse') {
  fireEvent.change(screen.getByTestId(ids.tokenInput), { target: { value: token } });
  fireEvent.change(screen.getByTestId(ids.passwordInput), { target: { value: password } });
  fireEvent.click(screen.getByTestId(ids.submit));
}

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('FileRecovery', () => {
  test('polls until a token is outstanding, then sets the new password', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const writeText = vi.fn(() => Promise.resolve());
    Object.assign(navigator, { clipboard: { writeText } });
    const status = vi
      .fn()
      .mockResolvedValueOnce(idle)
      .mockRejectedValueOnce(apiError({ code: 'network' }))
      .mockResolvedValue(active);
    const adapter = makeAdapter({ status });
    const onSignIn = vi.fn();
    const { container } = render(<FileRecovery adapter={adapter} onSignIn={onSignIn} />);
    expect((await screen.findByTestId(ids.triggerStep)).textContent).toContain(
      copy.triggerStep.posix,
    );
    expect((screen.getByTestId(ids.submit) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.queryByTestId(ids.usePasskey)).toBeNull();
    await expectNoAxeViolations(container);
    fireEvent.click(screen.getByTestId(ids.triggerCopy));
    await vi.waitFor(() =>
      expect(screen.getByTestId(ids.triggerCopy).textContent).toBe(copy.copied),
    );
    expect(writeText).toHaveBeenCalledWith(idle.triggerStep?.command);
    await act(() => vi.advanceTimersByTimeAsync(RECOVERY_POLL_MS));
    expect(screen.getByTestId(ids.statusError).textContent).toBe(copy.statusFailed);
    await act(() => vi.advanceTimersByTimeAsync(RECOVERY_POLL_MS));
    expect(screen.getByTestId(ids.tokenStep).textContent).toContain(
      copy.tokenStep['powershell-admin'],
    );
    expect(screen.queryByTestId(ids.statusError)).toBeNull();
    expect(screen.queryByTestId(ids.triggerStep)).toBeNull();
    expect(screen.getByTestId(ids.expires).textContent).toBe(`Expires ${active.expiresAt}`);
    await act(() => vi.advanceTimersByTimeAsync(RECOVERY_POLL_MS * 3));
    expect(status).toHaveBeenCalledTimes(3);
    vi.useRealTimers();
    fill();
    expect(await screen.findByTestId(ids.done)).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByTestId(ids.heading));
    expect(adapter.complete).toHaveBeenCalledWith(
      { token: 'tok', password: 'new horse' },
      expect.any(AbortSignal),
    );
    await expectNoAxeViolations(container);
    fireEvent.click(screen.getByTestId(ids.signIn));
    expect(onSignIn).toHaveBeenCalledOnce();
  });

  test('asks for both fields, then shows token, password and other refusals in place', async () => {
    const complete = vi
      .fn()
      .mockRejectedValueOnce(apiError({ code: 'permission_denied', field: 'token' }))
      .mockRejectedValueOnce(
        apiError({ code: 'invalid_input', field: 'password', message: 'Too short.' }),
      )
      .mockRejectedValueOnce(apiError({ code: 'rate_limited', retryAfter: 9 }))
      .mockRejectedValueOnce(apiError({ code: 'internal', message: 'Disk full.' }))
      .mockRejectedValueOnce(apiError({ code: 'aborted' }));
    render(<FileRecovery adapter={makeAdapter({ complete })} onSignIn={vi.fn()} />);
    await screen.findByTestId(ids.tokenStep);
    fireEvent.click(screen.getByTestId(ids.submit));
    expect(screen.getAllByText(copy.required)).toHaveLength(2);
    expect(complete).not.toHaveBeenCalled();
    fill();
    expect(await screen.findByText(copy.tokenInvalid)).toBeTruthy();
    fill();
    expect(await screen.findByText('Too short.')).toBeTruthy();
    expect(screen.queryByText(copy.tokenInvalid)).toBeNull();
    fill();
    expect((await screen.findByTestId(ids.error)).textContent).toBe('Wait 9s.');
    fill();
    await vi.waitFor(() => expect(screen.getByTestId(ids.error).textContent).toBe('Disk full.'));
    fill();
    await vi.waitFor(() => expect(complete).toHaveBeenCalledTimes(5));
    expect(screen.queryByTestId(ids.error)).toBeNull();
  });

  test('offers passkey recovery and a way back to sign-in', async () => {
    const onSignIn = vi.fn();
    const onUsePasskey = vi.fn();
    const status = vi.fn(() => Promise.reject(apiError({ code: 'aborted' })));
    render(
      <FileRecovery
        adapter={makeAdapter({ status })}
        onSignIn={onSignIn}
        onUsePasskey={onUsePasskey}
      />,
    );
    fireEvent.click(screen.getByTestId(ids.usePasskey));
    fireEvent.click(screen.getByTestId(ids.cancel));
    expect(onUsePasskey).toHaveBeenCalledOnce();
    expect(onSignIn).toHaveBeenCalledOnce();
    await vi.waitFor(() => expect(status).toHaveBeenCalledOnce());
    expect(screen.queryByTestId(ids.statusError)).toBeNull();
  });
});
