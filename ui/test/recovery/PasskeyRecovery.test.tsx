// @vitest-environment jsdom
import { expectNoAxeViolations } from '@mustardseednetworks/ui-shared/test/a11y';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import type { ApiError } from '../../src/errors.js';
import type { PasskeyRecoveryGrant } from '../../src/firstrun.js';
import type {
  PasskeyRecoveryAdapter,
  PasskeyRecoveryCopy,
  PasskeyRecoveryTestIds,
} from '../../src/recovery/adapter.js';
import { PasskeyRecovery } from '../../src/recovery/PasskeyRecovery.js';
import { getPasskeyCredential, supportsPasskeys } from '../../src/webauthn.js';

vi.mock('../../src/webauthn.js', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../src/webauthn.js')>()),
  getPasskeyCredential: vi.fn(),
  supportsPasskeys: vi.fn(() => true),
}));

const copy: PasskeyRecoveryCopy = {
  title: 'Reset your password',
  intro: 'Use your passkey to prove it is you.',
  start: 'Use passkey',
  cancel: 'Back to sign in',
  password: 'New password',
  passwordHint: 'Let your password manager suggest one.',
  submit: 'Save password',
  required: 'Required',
  done: 'Password saved. Every session has ended.',
  signIn: 'Sign in',
  noPasskey: 'No account here holds that passkey. Ask an administrator, or use the recovery file.',
  cancelled:
    'The passkey prompt closed. No passkey? Ask an administrator, or use the recovery file.',
  needsHostName: 'Passkeys need a host name. Open the product at its public address or localhost.',
  unsupported: 'This browser cannot use passkeys. Ask an administrator, or use the recovery file.',
  grantExpired: 'The passkey proof expired. Use your passkey again.',
  rateLimited: (seconds) =>
    seconds === undefined ? 'Too many attempts.' : `Too many attempts. Wait ${String(seconds)}s.`,
};

const ids: PasskeyRecoveryTestIds = {
  page: 'page',
  heading: 'heading',
  start: 'start',
  cancel: 'cancel',
  passwordInput: 'passwordInput',
  submit: 'submit',
  error: 'error',
  done: 'done',
  signIn: 'signIn',
};

const options = { challenge: 'c' } as unknown as PublicKeyCredentialRequestOptionsJSON;
const assertion = { id: 'cred' } as unknown as AuthenticationResponseJSON;
const grant: PasskeyRecoveryGrant = { grant: 'g', expiresAt: '2999-01-01T00:00:00Z' };

function apiError(fields: Partial<ApiError> & Pick<ApiError, 'code'>): ApiError {
  return { message: 'Something failed.', ...fields };
}

function makeAdapter(overrides: Partial<PasskeyRecoveryAdapter> = {}): PasskeyRecoveryAdapter {
  return {
    begin: vi.fn(() => Promise.resolve(options)),
    finish: vi.fn(() => Promise.resolve(grant)),
    complete: vi.fn(() => Promise.resolve()),
    onSignIn: vi.fn(),
    copy,
    testIds: ids,
    ...overrides,
  };
}

afterEach(() => {
  cleanup();
  vi.mocked(supportsPasskeys).mockReturnValue(true);
  vi.mocked(getPasskeyCredential).mockReset();
});

async function proveAndSubmit(password = 'new horse battery') {
  fireEvent.click(screen.getByTestId(ids.start));
  const input = await screen.findByTestId(ids.passwordInput);
  fireEvent.change(input, { target: { value: password } });
  fireEvent.submit(input);
  return input;
}

describe('PasskeyRecovery', () => {
  test('proves the passkey, saves the new password, then hands back to sign-in', async () => {
    vi.mocked(getPasskeyCredential).mockResolvedValue(assertion);
    const adapter = makeAdapter();
    const { container } = render(<PasskeyRecovery adapter={adapter} />);
    expect(screen.getByText(copy.intro)).toBeTruthy();
    await expectNoAxeViolations(container);
    const input = await proveAndSubmit();
    expect(input.getAttribute('autocomplete')).toBe('new-password');
    expect(await screen.findByTestId(ids.done)).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByTestId(ids.heading));
    expect(getPasskeyCredential).toHaveBeenCalledWith(options, expect.any(AbortSignal));
    expect(adapter.finish).toHaveBeenCalledWith(assertion, expect.any(AbortSignal));
    expect(adapter.complete).toHaveBeenCalledOnce();
    expect(adapter.complete).toHaveBeenCalledWith(
      { grant: 'g', password: 'new horse battery' },
      expect.any(AbortSignal),
    );
    await expectNoAxeViolations(container);
    fireEvent.click(screen.getByTestId(ids.signIn));
    expect(adapter.onSignIn).toHaveBeenCalledOnce();
  });

  test('a passkey no account holds says to ask an administrator or use the recovery file', async () => {
    vi.mocked(getPasskeyCredential).mockResolvedValue(assertion);
    const finish = vi.fn(() => Promise.reject(apiError({ code: 'unauthenticated' })));
    render(<PasskeyRecovery adapter={makeAdapter({ finish })} />);
    fireEvent.click(screen.getByTestId(ids.start));
    expect((await screen.findByTestId(ids.error)).textContent).toBe(copy.noPasskey);
    expect(screen.queryByTestId(ids.passwordInput)).toBeNull();
  });

  test('a cancelled or failed prompt says so, with the fallback, and can be tried again', async () => {
    vi.mocked(getPasskeyCredential)
      .mockRejectedValueOnce(new DOMException('closed', 'NotAllowedError'))
      .mockResolvedValueOnce(assertion);
    const adapter = makeAdapter();
    render(<PasskeyRecovery adapter={adapter} />);
    fireEvent.click(screen.getByTestId(ids.start));
    expect((await screen.findByTestId(ids.error)).textContent).toBe(copy.cancelled);
    expect(adapter.finish).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId(ids.start));
    expect(await screen.findByTestId(ids.passwordInput)).toBeTruthy();
    expect(screen.queryByTestId(ids.error)).toBeNull();
  });

  test.each([
    ['NotSupportedError', copy.unsupported],
    ['SecurityError', copy.needsHostName],
  ])('a browser that refuses the ceremony with %s says why', async (name, message) => {
    vi.mocked(getPasskeyCredential).mockRejectedValue(new DOMException('no', name));
    render(<PasskeyRecovery adapter={makeAdapter()} />);
    fireEvent.click(screen.getByTestId(ids.start));
    expect((await screen.findByTestId(ids.error)).textContent).toBe(message);
  });

  test('a browser without passkeys offers only the fallback and the way back', () => {
    vi.mocked(supportsPasskeys).mockReturnValue(false);
    const adapter = makeAdapter();
    render(<PasskeyRecovery adapter={adapter} />);
    expect(screen.getByText(copy.unsupported)).toBeTruthy();
    expect(screen.queryByTestId(ids.start)).toBeNull();
    fireEvent.click(screen.getByTestId(ids.cancel));
    expect(adapter.onSignIn).toHaveBeenCalledOnce();
  });

  test('a grant the server calls expired restarts the flow', async () => {
    vi.mocked(getPasskeyCredential).mockResolvedValue(assertion);
    const complete = vi.fn(() => Promise.reject(apiError({ code: 'unauthenticated' })));
    render(<PasskeyRecovery adapter={makeAdapter({ complete })} />);
    await proveAndSubmit();
    expect((await screen.findByTestId(ids.error)).textContent).toBe(copy.grantExpired);
    expect(screen.getByTestId(ids.start)).toBeTruthy();
    expect(screen.queryByTestId(ids.passwordInput)).toBeNull();
    expect(document.activeElement).toBe(screen.getByTestId(ids.heading));
  });

  test('a grant past its expiry restarts the flow without calling the server', async () => {
    vi.mocked(getPasskeyCredential).mockResolvedValue(assertion);
    const finish = vi.fn(() => Promise.resolve({ grant: 'g', expiresAt: '2000-01-01T00:00:00Z' }));
    const adapter = makeAdapter({ finish });
    render(<PasskeyRecovery adapter={adapter} />);
    await proveAndSubmit();
    expect((await screen.findByTestId(ids.error)).textContent).toBe(copy.grantExpired);
    expect(adapter.complete).not.toHaveBeenCalled();
  });

  test('a refused password stays on its field and keeps the grant', async () => {
    vi.mocked(getPasskeyCredential).mockResolvedValue(assertion);
    const complete = vi
      .fn<PasskeyRecoveryAdapter['complete']>()
      .mockRejectedValueOnce(
        apiError({ code: 'invalid_input', field: 'password', message: 'Too short.' }),
      )
      .mockResolvedValueOnce(undefined);
    render(<PasskeyRecovery adapter={makeAdapter({ complete })} />);
    const input = await proveAndSubmit('short');
    expect(await screen.findByText('Too short.')).toBeTruthy();
    expect(input.getAttribute('aria-invalid')).toBe('true');
    fireEvent.change(input, { target: { value: 'a much longer passphrase' } });
    expect(input.getAttribute('aria-invalid')).not.toBe('true');
    fireEvent.submit(input);
    expect(await screen.findByTestId(ids.done)).toBeTruthy();
    expect(complete).toHaveBeenLastCalledWith(
      { grant: 'g', password: 'a much longer passphrase' },
      expect.any(AbortSignal),
    );
  });

  test('an empty password is refused before any request', async () => {
    vi.mocked(getPasskeyCredential).mockResolvedValue(assertion);
    const adapter = makeAdapter();
    render(<PasskeyRecovery adapter={adapter} />);
    const input = await proveAndSubmit('');
    expect(await screen.findByText(copy.required)).toBeTruthy();
    expect(input.getAttribute('aria-invalid')).toBe('true');
    expect(adapter.complete).not.toHaveBeenCalled();
  });

  test('other failures show the server message and hint, and rate limits their own copy', async () => {
    vi.mocked(getPasskeyCredential).mockResolvedValue(assertion);
    const begin = vi
      .fn<PasskeyRecoveryAdapter['begin']>()
      .mockRejectedValueOnce(apiError({ code: 'rate_limited', retryAfter: 30 }))
      .mockResolvedValue(options);
    const complete = vi.fn(() =>
      Promise.reject(apiError({ code: 'internal', message: 'Disk full.', hint: 'Free space.' })),
    );
    render(<PasskeyRecovery adapter={makeAdapter({ begin, complete })} />);
    fireEvent.click(screen.getByTestId(ids.start));
    expect((await screen.findByTestId(ids.error)).textContent).toBe('Too many attempts. Wait 30s.');
    await proveAndSubmit();
    expect((await screen.findByTestId(ids.error)).textContent).toBe('Disk full.Free space.');
    expect(screen.getByTestId(ids.passwordInput)).toBeTruthy();
  });

  test('an aborted request shows nothing', async () => {
    const begin = vi.fn(() => Promise.reject(apiError({ code: 'aborted' })));
    render(<PasskeyRecovery adapter={makeAdapter({ begin })} />);
    fireEvent.click(screen.getByTestId(ids.start));
    await vi.waitFor(() => expect(begin).toHaveBeenCalledOnce());
    await Promise.resolve();
    expect(screen.queryByTestId(ids.error)).toBeNull();
  });

  test('Cancel on the password form goes back to sign-in', async () => {
    vi.mocked(getPasskeyCredential).mockResolvedValue(assertion);
    const adapter = makeAdapter();
    render(<PasskeyRecovery adapter={adapter} />);
    fireEvent.click(screen.getByTestId(ids.start));
    await screen.findByTestId(ids.passwordInput);
    fireEvent.click(screen.getByTestId(ids.cancel));
    expect(adapter.onSignIn).toHaveBeenCalledOnce();
  });
});
