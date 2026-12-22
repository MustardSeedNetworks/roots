// @vitest-environment jsdom
import { expectNoAxeViolations } from '@mustardseednetworks/ui-shared/test/a11y';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import type { ApiError } from '../../src/errors.js';
import type { SignInAdapter, SignInCopy, SignInTestIds } from '../../src/signin/adapter.js';
import { SignIn } from '../../src/signin/SignIn.js';
import { getPasskeyCredential, supportsPasskeys } from '../../src/webauthn.js';

vi.mock('../../src/webauthn.js', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../src/webauthn.js')>()),
  getPasskeyCredential: vi.fn(),
  supportsPasskeys: vi.fn(() => true),
}));

const copy: SignInCopy = {
  title: 'Sign in',
  username: 'Username',
  password: 'Password',
  submit: 'Sign in',
  required: 'Required',
  invalid: 'Wrong username or password.',
  forgotPassword: 'Forgot password?',
  passkey: 'Sign in with a passkey',
  passkeyUnknown: 'No account here holds that passkey.',
  passkeyCancelled: 'The passkey prompt closed.',
  passkeyNeedsHostName:
    'Passkeys need a host name. Open the product at its public address or localhost.',
  totpTitle: 'Enter your code',
  totpIntro: 'Open your authenticator app.',
  totpCode: 'Code',
  totpSubmit: 'Verify',
  totpBack: 'Back',
  totpInvalid: 'That code was wrong. Enter your password and a new code.',
  totpExpired: 'The sign-in expired. Sign in again.',
  rateLimited: (s) => (s === undefined ? 'Too many attempts.' : `Wait ${String(s)}s.`),
};

const ids: SignInTestIds = {
  page: 'page',
  heading: 'heading',
  notice: 'notice',
  usernameInput: 'username',
  passwordInput: 'password',
  submit: 'submit',
  forgotPassword: 'forgot',
  passkey: 'passkey',
  totpCodeInput: 'code',
  totpSubmit: 'verify',
  totpBack: 'back',
  error: 'error',
};

const options = { challenge: 'c' } as unknown as PublicKeyCredentialRequestOptionsJSON;
const assertion = { id: 'cred' } as unknown as AuthenticationResponseJSON;

function apiError(fields: Partial<ApiError> & Pick<ApiError, 'code'>): ApiError {
  return { message: 'Server said no.', ...fields };
}

function makeAdapter(overrides: Partial<SignInAdapter> = {}): SignInAdapter {
  return {
    password: vi.fn(() => Promise.resolve({ status: 'signed-in' as const })),
    totp: vi.fn(() => Promise.resolve()),
    copy,
    testIds: ids,
    ...overrides,
  };
}

function typeCredentials(username = 'admin', password = 'correct horse') {
  fireEvent.change(screen.getByTestId(ids.usernameInput), { target: { value: username } });
  fireEvent.change(screen.getByTestId(ids.passwordInput), { target: { value: password } });
  fireEvent.click(screen.getByTestId(ids.submit));
}

afterEach(() => {
  cleanup();
  vi.mocked(supportsPasskeys).mockReturnValue(true);
  vi.mocked(getPasskeyCredential).mockReset();
});

describe('SignIn', () => {
  test('signs in with a username and password', async () => {
    const adapter = makeAdapter();
    const onSignedIn = vi.fn();
    const { container } = render(
      <SignIn adapter={adapter} onSignedIn={onSignedIn} notice="Your session expired." />,
    );
    expect(screen.getByTestId(ids.notice).textContent).toBe('Your session expired.');
    expect(screen.queryByTestId(ids.forgotPassword)).toBeNull();
    expect(screen.queryByTestId(ids.passkey)).toBeNull();
    expect(screen.getByTestId(ids.usernameInput).getAttribute('autocomplete')).toBe(
      'username webauthn',
    );
    await expectNoAxeViolations(container);
    typeCredentials();
    await vi.waitFor(() => expect(onSignedIn).toHaveBeenCalledOnce());
    expect(adapter.password).toHaveBeenCalledWith(
      { username: 'admin', password: 'correct horse' },
      expect.any(AbortSignal),
    );
    expect((screen.getByTestId(ids.passwordInput) as HTMLInputElement).value).toBe('');
  });

  test('asks for both fields before sending anything', () => {
    const adapter = makeAdapter();
    render(<SignIn adapter={adapter} onSignedIn={vi.fn()} />);
    fireEvent.click(screen.getByTestId(ids.submit));
    expect(screen.getAllByText(copy.required)).toHaveLength(2);
    expect(adapter.password).not.toHaveBeenCalled();
    fireEvent.change(screen.getByTestId(ids.usernameInput), { target: { value: 'a' } });
    fireEvent.change(screen.getByTestId(ids.passwordInput), { target: { value: 'b' } });
    expect(screen.queryByText(copy.required)).toBeNull();
  });

  test('wrong credentials, a lock and other failures are told apart', async () => {
    const password = vi
      .fn()
      .mockRejectedValueOnce(apiError({ code: 'unauthenticated' }))
      .mockRejectedValueOnce(apiError({ code: 'rate_limited', retryAfter: 30 }))
      .mockRejectedValueOnce(apiError({ code: 'unavailable', message: 'Daemon down.' }))
      .mockRejectedValueOnce(apiError({ code: 'aborted' }));
    render(<SignIn adapter={makeAdapter({ password })} onSignedIn={vi.fn()} />);
    typeCredentials();
    expect((await screen.findByTestId(ids.error)).textContent).toBe(copy.invalid);
    expect((screen.getByTestId(ids.passwordInput) as HTMLInputElement).value).toBe('');
    typeCredentials();
    await vi.waitFor(() => expect(screen.getByTestId(ids.error).textContent).toBe('Wait 30s.'));
    typeCredentials();
    await vi.waitFor(() => expect(screen.getByTestId(ids.error).textContent).toBe('Daemon down.'));
    typeCredentials();
    await vi.waitFor(() => expect(password).toHaveBeenCalledTimes(4));
    expect(screen.queryByTestId(ids.error)).toBeNull();
  });

  test('a second factor asks for the authenticator code, then signs in', async () => {
    const adapter = makeAdapter({
      password: vi.fn(() => Promise.resolve({ status: 'totp-required' as const, challenge: 'm1' })),
      totp: vi.fn(() => Promise.resolve()),
    });
    const onSignedIn = vi.fn();
    const { container } = render(
      <SignIn adapter={adapter} onSignedIn={onSignedIn} notice="n" extras={<p>SSO</p>} />,
    );
    typeCredentials();
    const code = await screen.findByTestId(ids.totpCodeInput);
    expect(document.activeElement).toBe(screen.getByTestId(ids.heading));
    expect(screen.getByTestId(ids.heading).textContent).toBe(copy.totpTitle);
    expect(screen.queryByTestId(ids.notice)).toBeNull();
    expect(screen.queryByText('SSO')).toBeNull();
    expect(code.getAttribute('autocomplete')).toBe('one-time-code');
    await expectNoAxeViolations(container);
    fireEvent.click(screen.getByTestId(ids.totpSubmit));
    expect(screen.getByText(copy.required)).toBeTruthy();
    fireEvent.change(code, { target: { value: '000000' } });
    expect(screen.queryByText(copy.required)).toBeNull();
    fireEvent.change(code, { target: { value: ' 123456 ' } });
    fireEvent.click(screen.getByTestId(ids.totpSubmit));
    await vi.waitFor(() => expect(onSignedIn).toHaveBeenCalledOnce());
    expect(adapter.totp).toHaveBeenLastCalledWith(
      { challenge: 'm1', code: '123456' },
      expect.any(AbortSignal),
    );
  });

  test('a wrong code spends the challenge: the password is asked again', async () => {
    const adapter = makeAdapter({
      password: vi
        .fn()
        .mockResolvedValueOnce({ status: 'totp-required' as const, challenge: 'm1' })
        .mockResolvedValueOnce({ status: 'totp-required' as const, challenge: 'm2' }),
      totp: vi
        .fn()
        .mockRejectedValueOnce(apiError({ code: 'unauthenticated', field: 'code' }))
        .mockResolvedValueOnce(undefined),
    });
    const onSignedIn = vi.fn();
    render(<SignIn adapter={adapter} onSignedIn={onSignedIn} />);
    typeCredentials();
    fireEvent.change(await screen.findByTestId(ids.totpCodeInput), {
      target: { value: '000000' },
    });
    fireEvent.click(screen.getByTestId(ids.totpSubmit));

    expect((await screen.findByTestId(ids.error)).textContent).toBe(copy.totpInvalid);
    const password = screen.getByTestId(ids.passwordInput) as HTMLInputElement;
    expect(password.value).toBe('');
    expect(document.activeElement).toBe(password);
    expect(screen.queryByTestId(ids.totpCodeInput)).toBeNull();

    typeCredentials();
    fireEvent.change(await screen.findByTestId(ids.totpCodeInput), {
      target: { value: '123456' },
    });
    fireEvent.click(screen.getByTestId(ids.totpSubmit));
    await vi.waitFor(() => expect(onSignedIn).toHaveBeenCalledOnce());
    expect(adapter.totp).toHaveBeenLastCalledWith(
      { challenge: 'm2', code: '123456' },
      expect.any(AbortSignal),
    );
  });

  test('a rate limit or outage on the code step keeps the code step', async () => {
    const adapter = makeAdapter({
      password: vi.fn(() => Promise.resolve({ status: 'totp-required' as const, challenge: 'm1' })),
      totp: vi
        .fn()
        .mockRejectedValueOnce(apiError({ code: 'rate_limited', retryAfter: 30 }))
        .mockRejectedValueOnce(apiError({ code: 'unavailable', message: 'Daemon down.' })),
    });
    render(<SignIn adapter={adapter} onSignedIn={vi.fn()} />);
    typeCredentials();
    fireEvent.change(await screen.findByTestId(ids.totpCodeInput), { target: { value: '1' } });
    fireEvent.click(screen.getByTestId(ids.totpSubmit));
    expect((await screen.findByTestId(ids.error)).textContent).toBe('Wait 30s.');
    fireEvent.change(screen.getByTestId(ids.totpCodeInput), { target: { value: '2' } });
    fireEvent.click(screen.getByTestId(ids.totpSubmit));
    await vi.waitFor(() => expect(screen.getByTestId(ids.error).textContent).toBe('Daemon down.'));
    expect(screen.getByTestId(ids.totpCodeInput)).toBeTruthy();
    expect(adapter.password).toHaveBeenCalledOnce();
  });

  test('an expired challenge goes back to the password form; Back does too', async () => {
    const adapter = makeAdapter({
      password: vi.fn(() => Promise.resolve({ status: 'totp-required' as const, challenge: 'm' })),
      totp: vi
        .fn()
        .mockRejectedValueOnce(apiError({ code: 'unauthenticated' }))
        .mockRejectedValueOnce(apiError({ code: 'aborted' })),
    });
    render(<SignIn adapter={adapter} onSignedIn={vi.fn()} extras={<p>SSO</p>} />);
    typeCredentials();
    fireEvent.change(await screen.findByTestId(ids.totpCodeInput), { target: { value: '1' } });
    fireEvent.click(screen.getByTestId(ids.totpSubmit));
    expect((await screen.findByTestId(ids.error)).textContent).toBe(copy.totpExpired);
    expect(screen.getByTestId(ids.usernameInput)).toBeTruthy();
    expect(screen.getByText('SSO')).toBeTruthy();
    typeCredentials();
    fireEvent.change(await screen.findByTestId(ids.totpCodeInput), { target: { value: '2' } });
    fireEvent.click(screen.getByTestId(ids.totpSubmit));
    await vi.waitFor(() => expect(adapter.totp).toHaveBeenCalledTimes(2));
    await vi.waitFor(() =>
      expect((screen.getByTestId(ids.totpBack) as HTMLButtonElement).disabled).toBe(false),
    );
    fireEvent.click(screen.getByTestId(ids.totpBack));
    expect(screen.getByTestId(ids.heading).textContent).toBe(copy.title);
    expect(screen.queryByTestId(ids.error)).toBeNull();
  });

  test('signs in with a passkey, and names a cancelled or unknown one', async () => {
    const finish = vi
      .fn()
      .mockRejectedValueOnce(apiError({ code: 'unauthenticated' }))
      .mockRejectedValueOnce(apiError({ code: 'aborted' }))
      .mockResolvedValueOnce(undefined);
    const begin = vi.fn(() => Promise.resolve(options));
    const onSignedIn = vi.fn();
    const onForgotPassword = vi.fn();
    render(
      <SignIn
        adapter={makeAdapter({ passkey: { begin, finish } })}
        onSignedIn={onSignedIn}
        onForgotPassword={onForgotPassword}
      />,
    );
    vi.mocked(getPasskeyCredential)
      .mockRejectedValueOnce(new DOMException('closed', 'NotAllowedError'))
      .mockResolvedValue(assertion);
    fireEvent.click(screen.getByTestId(ids.passkey));
    expect((await screen.findByTestId(ids.error)).textContent).toBe(copy.passkeyCancelled);
    fireEvent.click(screen.getByTestId(ids.passkey));
    await vi.waitFor(() =>
      expect(screen.getByTestId(ids.error).textContent).toBe(copy.passkeyUnknown),
    );
    fireEvent.click(screen.getByTestId(ids.passkey));
    await vi.waitFor(() => expect(finish).toHaveBeenCalledTimes(2));
    expect(screen.queryByTestId(ids.error)).toBeNull();
    fireEvent.click(screen.getByTestId(ids.passkey));
    await vi.waitFor(() => expect(onSignedIn).toHaveBeenCalledOnce());
    expect(finish).toHaveBeenLastCalledWith(assertion, expect.any(AbortSignal));
    fireEvent.click(screen.getByTestId(ids.forgotPassword));
    expect(onForgotPassword).toHaveBeenCalledOnce();
  });

  test('says a passkey needs a host name when the browser refuses the address', async () => {
    const finish = vi.fn();
    const passkey = { begin: vi.fn(() => Promise.resolve(options)), finish };
    vi.mocked(getPasskeyCredential).mockRejectedValue(
      new DOMException('This is an invalid domain.', 'SecurityError'),
    );
    render(<SignIn adapter={makeAdapter({ passkey })} onSignedIn={vi.fn()} />);
    fireEvent.click(screen.getByTestId(ids.passkey));
    expect((await screen.findByTestId(ids.error)).textContent).toBe(copy.passkeyNeedsHostName);
    expect(finish).not.toHaveBeenCalled();
  });

  test('hides the passkey button where the browser cannot use passkeys', () => {
    vi.mocked(supportsPasskeys).mockReturnValue(false);
    const passkey = { begin: vi.fn(), finish: vi.fn() };
    render(<SignIn adapter={makeAdapter({ passkey })} onSignedIn={vi.fn()} />);
    expect(screen.queryByTestId(ids.passkey)).toBeNull();
  });
});
