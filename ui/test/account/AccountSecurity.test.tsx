// @vitest-environment jsdom
import { expectNoAxeViolations } from '@mustardseednetworks/ui-shared/test/a11y';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { AccountSecurity } from '../../src/account/AccountSecurity.js';
import type {
  AccountAdapter,
  AccountCopy,
  AccountTestIds,
  PasskeyEntry,
  PasskeysCapability,
  TotpAccountCapability,
} from '../../src/account/adapter.js';
import type { ApiError } from '../../src/errors.js';
import { createPasskeyCredential, supportsPasskeys } from '../../src/webauthn.js';

vi.mock('../../src/webauthn.js', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../src/webauthn.js')>()),
  createPasskeyCredential: vi.fn(),
  supportsPasskeys: vi.fn(() => true),
}));

const copy: AccountCopy = {
  title: 'Account security',
  currentPassword: 'Current password',
  required: 'Required',
  cancel: 'Cancel',
  rateLimited: (s) => (s === undefined ? 'Too many attempts.' : `Wait ${String(s)}s.`),
  passwordWrong: 'That password is wrong.',
  password: {
    heading: 'Password',
    newPassword: 'New password',
    hint: 'Let your password manager suggest one.',
    change: 'Change password',
    save: 'Save password',
    saved: 'Password changed.',
  },
  passkeys: {
    heading: 'Passkeys',
    intro: 'Sign in without a password.',
    none: 'No passkeys yet.',
    add: 'Add a passkey',
    name: 'Name',
    defaultName: 'My passkey',
    save: 'Save',
    created: (at) => `Added ${at.toISOString()}`,
    lastUsed: (at) => `Used ${at.toISOString()}`,
    rename: 'Rename',
    remove: 'Remove',
    removeConfirm: (name) => `Remove ${name}? Your password still signs you in.`,
    added: 'Passkey added.',
    renamed: 'Passkey renamed.',
    removed: 'Passkey removed.',
    cancelled: 'The passkey prompt closed.',
    needsHostName:
      'Passkeys need a host name. Open the product at its public address or localhost.',
    unsupported: 'This browser cannot use passkeys.',
  },
  totp: {
    heading: 'Authenticator app',
    on: 'On',
    off: 'Off',
    setUp: 'Set up',
    secret: 'Or type this key:',
    code: 'Code',
    verify: 'Verify',
    remove: 'Remove',
    enabled: 'Authenticator app on.',
    removed: 'Authenticator app removed.',
    codeWrong: 'Wrong code.',
  },
  signOut: { heading: 'Session', button: 'Sign out' },
};

const ids: AccountTestIds = {
  page: 'page',
  heading: 'heading',
  error: 'error',
  success: 'success',
  currentPasswordInput: 'current',
  confirm: 'confirm',
  cancel: 'cancel',
  passwordChange: 'passwordChange',
  newPasswordInput: 'next',
  passkeysList: 'passkeys',
  passkeyRow: 'pk',
  passkeyNameInput: 'pkName',
  passkeyAdd: 'pkAdd',
  totpStatus: 'totpStatus',
  totpSetUp: 'totpSetUp',
  totpRemove: 'totpRemove',
  totpSecret: 'totpSecret',
  totpCodeInput: 'totpCode',
  signOut: 'signOut',
};

const laptop: PasskeyEntry = {
  id: 'a1',
  name: 'Laptop',
  createdAt: '2026-01-01T00:00:00.000Z',
  lastUsedAt: '2026-02-01T00:00:00.000Z',
};
const phone: PasskeyEntry = { id: 'b2', name: 'Phone', createdAt: '2026-03-01T00:00:00.000Z' };

function apiError(fields: Partial<ApiError> & Pick<ApiError, 'code'>): ApiError {
  return { message: 'Server said no.', ...fields };
}

function makePasskeys(overrides: Partial<PasskeysCapability> = {}): PasskeysCapability {
  return {
    list: vi.fn(() => Promise.resolve([laptop, phone])),
    begin: vi.fn(() =>
      Promise.resolve({ challenge: 'c' } as unknown as PublicKeyCredentialCreationOptionsJSON),
    ),
    finish: vi.fn(() => Promise.resolve()),
    rename: vi.fn(() => Promise.resolve()),
    remove: vi.fn(() => Promise.resolve()),
    ...overrides,
  };
}

function makeTotp(overrides: Partial<TotpAccountCapability> = {}): TotpAccountCapability {
  return {
    enabled: vi.fn(() => Promise.resolve(false)),
    begin: vi.fn(() => Promise.resolve({ secret: 'JBSWY3DP', uri: 'otpauth://totp/x' })),
    confirm: vi.fn(() => Promise.resolve()),
    remove: vi.fn(() => Promise.resolve()),
    renderQr: (uri) => <p>QR {uri}</p>,
    ...overrides,
  };
}

function makeAdapter(overrides: Partial<AccountAdapter> = {}): AccountAdapter {
  return {
    changePassword: vi.fn(() => Promise.resolve()),
    signOut: vi.fn(() => Promise.resolve()),
    passkeys: makePasskeys(),
    totp: makeTotp(),
    copy,
    testIds: ids,
    ...overrides,
  };
}

const type = (testId: string, value: string) =>
  fireEvent.change(screen.getByTestId(testId), { target: { value } });

afterEach(() => {
  cleanup();
  vi.mocked(supportsPasskeys).mockReturnValue(true);
  vi.mocked(createPasskeyCredential).mockReset();
});

describe('AccountSecurity', () => {
  test('changes the password, and shows a wrong current password or a policy refusal in place', async () => {
    const changePassword = vi
      .fn()
      .mockRejectedValueOnce(apiError({ code: 'permission_denied', field: 'password' }))
      .mockRejectedValueOnce(
        apiError({ code: 'invalid_input', field: 'newPassword', message: 'Too short.' }),
      )
      .mockResolvedValueOnce(undefined);
    const adapter = makeAdapter({ changePassword });
    const { container } = render(<AccountSecurity adapter={adapter} onSignedOut={vi.fn()} />);
    expect(await screen.findByTestId(`${ids.passkeyRow}-a1`)).toBeTruthy();
    await expectNoAxeViolations(container);
    fireEvent.click(screen.getByTestId(ids.passwordChange));
    expect((screen.getByTestId(ids.passkeyAdd) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(screen.getByTestId(ids.confirm));
    expect(screen.getAllByText(copy.required)).toHaveLength(2);
    type(ids.currentPasswordInput, 'old');
    type(ids.newPasswordInput, 'x');
    fireEvent.click(screen.getByTestId(ids.confirm));
    expect(await screen.findByText(copy.passwordWrong)).toBeTruthy();
    expect(screen.queryByTestId(ids.success)).toBeNull();
    fireEvent.click(screen.getByTestId(ids.confirm));
    expect(await screen.findByText('Too short.')).toBeTruthy();
    type(ids.newPasswordInput, 'long enough now');
    fireEvent.click(screen.getByTestId(ids.confirm));
    expect((await screen.findByTestId(ids.success)).textContent).toBe(copy.password.saved);
    expect(changePassword).toHaveBeenLastCalledWith(
      { currentPassword: 'old', newPassword: 'long enough now' },
      expect.any(AbortSignal),
    );
    expect(screen.queryByTestId(ids.newPasswordInput)).toBeNull();
    await expectNoAxeViolations(container);
  });

  test('says how many API tokens outlive a new password, and revokes them only when asked', async () => {
    const changePassword = vi.fn(() => Promise.resolve());
    const count = vi
      .fn()
      .mockResolvedValueOnce(2)
      .mockResolvedValueOnce(2)
      .mockResolvedValueOnce(0)
      .mockRejectedValueOnce(apiError({ code: 'internal', message: 'No answer.' }));
    const apiTokens = {
      count,
      staying: (n: number) => `${String(n)} API tokens stay active.`,
      revokeAll: 'Also revoke all API tokens',
      testId: 'revokeTokens',
    };
    const { container } = render(
      <AccountSecurity
        adapter={makeAdapter({ changePassword, apiTokens })}
        onSignedOut={vi.fn()}
      />,
    );
    const change = async () => {
      type(ids.currentPasswordInput, 'old');
      type(ids.newPasswordInput, 'new');
      fireEvent.click(screen.getByTestId(ids.confirm));
      await screen.findByTestId(ids.success);
    };

    fireEvent.click(screen.getByTestId(ids.passwordChange));
    const box = await screen.findByRole<HTMLInputElement>('checkbox', {
      name: apiTokens.revokeAll,
    });
    expect(box.checked).toBe(false);
    expect(screen.getByText('2 API tokens stay active.')).toBeTruthy();
    await expectNoAxeViolations(container);
    await change();
    expect(changePassword).toHaveBeenLastCalledWith(
      { currentPassword: 'old', newPassword: 'new' },
      expect.any(AbortSignal),
    );

    fireEvent.click(screen.getByTestId(ids.passwordChange));
    fireEvent.click(await screen.findByTestId(apiTokens.testId));
    await change();
    expect(changePassword).toHaveBeenLastCalledWith(
      { currentPassword: 'old', newPassword: 'new', revokeApiTokens: true },
      expect.any(AbortSignal),
    );

    // The last tick does not carry over, and with no tokens there is no choice.
    fireEvent.click(screen.getByTestId(ids.passwordChange));
    await vi.waitFor(() => expect(count).toHaveBeenCalledTimes(3));
    expect(screen.queryByTestId(apiTokens.testId)).toBeNull();
    await change();
    expect(changePassword).toHaveBeenLastCalledWith(
      { currentPassword: 'old', newPassword: 'new' },
      expect.any(AbortSignal),
    );

    fireEvent.click(screen.getByTestId(ids.passwordChange));
    expect((await screen.findByTestId(ids.error)).textContent).toBe('No answer.');
  });

  test('adds, renames and removes passkeys, re-reading the list after each', async () => {
    const passkeys = makePasskeys();
    vi.mocked(createPasskeyCredential)
      .mockRejectedValueOnce(new DOMException('closed', 'NotAllowedError'))
      .mockResolvedValue({ id: 'new' } as unknown as RegistrationResponseJSON);
    render(<AccountSecurity adapter={makeAdapter({ passkeys })} onSignedOut={vi.fn()} />);
    const row = await screen.findByTestId(`${ids.passkeyRow}-a1`);
    expect(row.textContent).toContain('Used 2026-02-01');
    expect(screen.getByTestId(`${ids.passkeyRow}-b2`).textContent).not.toContain('Used');

    fireEvent.click(screen.getByTestId(ids.passkeyAdd));
    expect((screen.getByTestId(ids.passkeyNameInput) as HTMLInputElement).value).toBe(
      copy.passkeys.defaultName,
    );
    type(ids.passkeyNameInput, ' Key ');
    type(ids.currentPasswordInput, 'pw');
    fireEvent.click(screen.getByTestId(ids.confirm));
    expect((await screen.findByTestId(ids.error)).textContent).toBe(copy.passkeys.cancelled);
    fireEvent.click(screen.getByTestId(ids.confirm));
    expect((await screen.findByTestId(ids.success)).textContent).toBe(copy.passkeys.added);
    expect(passkeys.begin).toHaveBeenLastCalledWith('pw', expect.any(AbortSignal));
    expect(passkeys.finish).toHaveBeenCalledWith({ id: 'new' }, 'Key', expect.any(AbortSignal));
    expect(passkeys.list).toHaveBeenCalledTimes(2);

    fireEvent.click(screen.getByTestId(`${ids.passkeyRow}-a1-rename`));
    expect((screen.getByTestId(ids.passkeyNameInput) as HTMLInputElement).value).toBe('Laptop');
    expect(screen.queryByTestId(ids.success)).toBeNull();
    type(ids.passkeyNameInput, ' ');
    fireEvent.click(screen.getByTestId(ids.confirm));
    expect(screen.getByText(copy.required)).toBeTruthy();
    type(ids.passkeyNameInput, 'Work laptop');
    fireEvent.click(screen.getByTestId(ids.confirm));
    expect((await screen.findByTestId(ids.success)).textContent).toBe(copy.passkeys.renamed);
    expect(passkeys.rename).toHaveBeenCalledWith('a1', 'Work laptop', expect.any(AbortSignal));

    fireEvent.click(screen.getByTestId(`${ids.passkeyRow}-b2-remove`));
    expect(screen.getByText(copy.passkeys.removeConfirm('Phone'))).toBeTruthy();
    type(ids.currentPasswordInput, 'pw');
    fireEvent.click(screen.getByTestId(ids.confirm));
    expect((await screen.findByTestId(ids.success)).textContent).toBe(copy.passkeys.removed);
    expect(passkeys.remove).toHaveBeenCalledWith('b2', 'pw', expect.any(AbortSignal));
  });

  test('says a passkey needs a host name when the browser refuses the address', async () => {
    const passkeys = makePasskeys();
    vi.mocked(createPasskeyCredential).mockRejectedValue(
      new DOMException('This is an invalid domain.', 'SecurityError'),
    );
    render(<AccountSecurity adapter={makeAdapter({ passkeys })} onSignedOut={vi.fn()} />);
    fireEvent.click(await screen.findByTestId(ids.passkeyAdd));
    type(ids.currentPasswordInput, 'pw');
    fireEvent.click(screen.getByTestId(ids.confirm));
    expect((await screen.findByTestId(ids.error)).textContent).toBe(copy.passkeys.needsHostName);
    expect(passkeys.finish).not.toHaveBeenCalled();
  });

  test('embedded, it leaves the heading and frame to the product', async () => {
    const { container } = render(
      <section aria-label="Account">
        <AccountSecurity adapter={makeAdapter()} onSignedOut={vi.fn()} embedded />
      </section>,
    );
    expect(await screen.findByTestId(`${ids.passkeyRow}-a1`)).toBeTruthy();
    expect(screen.queryByTestId(ids.heading)).toBeNull();
    expect(screen.getByTestId(ids.passwordChange)).toBeTruthy();
    await expectNoAxeViolations(container);
  });

  test('an empty list says so; an unsupported browser cannot add', async () => {
    vi.mocked(supportsPasskeys).mockReturnValue(false);
    const passkeys = makePasskeys({ list: vi.fn(() => Promise.resolve([])) });
    render(<AccountSecurity adapter={makeAdapter({ passkeys })} onSignedOut={vi.fn()} />);
    expect(await screen.findByText(copy.passkeys.none)).toBeTruthy();
    expect(screen.getByText(copy.passkeys.unsupported)).toBeTruthy();
    expect(screen.queryByTestId(ids.passkeyAdd)).toBeNull();
  });

  test('sets up and removes the authenticator app', async () => {
    const enabled = vi.fn().mockResolvedValueOnce(false).mockResolvedValue(true);
    const totp = makeTotp({
      enabled,
      confirm: vi
        .fn()
        .mockRejectedValueOnce(apiError({ code: 'unauthenticated', field: 'code' }))
        .mockRejectedValueOnce(apiError({ code: 'rate_limited', retryAfter: 5 }))
        .mockResolvedValueOnce(undefined),
    });
    render(<AccountSecurity adapter={makeAdapter({ totp })} onSignedOut={vi.fn()} />);
    expect((await screen.findByTestId(ids.totpStatus)).textContent).toBe(copy.totp.off);
    fireEvent.click(screen.getByTestId(ids.totpSetUp));
    type(ids.currentPasswordInput, 'pw');
    fireEvent.click(screen.getByTestId(ids.confirm));
    expect((await screen.findByTestId(ids.totpSecret)).textContent).toBe('JBSWY3DP');
    expect(screen.getByText('QR otpauth://totp/x')).toBeTruthy();
    expect(screen.queryByTestId(ids.success)).toBeNull();
    type(ids.totpCodeInput, '000000');
    fireEvent.click(screen.getByTestId(ids.confirm));
    expect(await screen.findByText(copy.totp.codeWrong)).toBeTruthy();
    type(ids.totpCodeInput, ' 123456 ');
    fireEvent.click(screen.getByTestId(ids.confirm));
    expect((await screen.findByTestId(ids.error)).textContent).toBe('Wait 5s.');
    fireEvent.click(screen.getByTestId(ids.confirm));
    expect((await screen.findByTestId(ids.success)).textContent).toBe(copy.totp.enabled);
    expect(totp.confirm).toHaveBeenLastCalledWith('123456', expect.any(AbortSignal));
    expect((await screen.findByTestId(ids.totpStatus)).textContent).toBe(copy.totp.on);

    fireEvent.click(screen.getByTestId(ids.totpRemove));
    fireEvent.click(screen.getByTestId(ids.confirm));
    expect(screen.getAllByText(copy.required)).toHaveLength(2);
    type(ids.currentPasswordInput, 'pw');
    type(ids.totpCodeInput, '654321');
    fireEvent.click(screen.getByTestId(ids.confirm));
    expect((await screen.findByTestId(ids.success)).textContent).toBe(copy.totp.removed);
    expect(totp.remove).toHaveBeenCalledWith(
      { password: 'pw', code: '654321' },
      expect.any(AbortSignal),
    );
  });

  test('cancel closes a change without saving; sign-out ends the session', async () => {
    const onSignedOut = vi.fn();
    const signOut = vi
      .fn()
      .mockRejectedValueOnce(apiError({ code: 'unavailable', message: 'Daemon down.' }))
      .mockRejectedValueOnce(apiError({ code: 'aborted' }))
      .mockResolvedValueOnce(undefined);
    const { passkeys: _p, totp: _t, ...base } = makeAdapter({ signOut });
    const adapter: AccountAdapter = base;
    render(<AccountSecurity adapter={adapter} onSignedOut={onSignedOut} />);
    expect(screen.queryByTestId(ids.passkeysList)).toBeNull();
    expect(screen.queryByTestId(ids.totpStatus)).toBeNull();
    fireEvent.click(screen.getByTestId(ids.passwordChange));
    fireEvent.click(screen.getByTestId(ids.cancel));
    expect(screen.queryByTestId(ids.currentPasswordInput)).toBeNull();
    expect(adapter.changePassword).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId(ids.signOut));
    expect((await screen.findByTestId(ids.error)).textContent).toBe('Daemon down.');
    fireEvent.click(screen.getByTestId(ids.signOut));
    await vi.waitFor(() => expect(signOut).toHaveBeenCalledTimes(2));
    await vi.waitFor(() =>
      expect((screen.getByTestId(ids.signOut) as HTMLButtonElement).disabled).toBe(false),
    );
    fireEvent.click(screen.getByTestId(ids.signOut));
    await vi.waitFor(() => expect(onSignedOut).toHaveBeenCalledOnce());
  });

  test('a list that cannot be read says why; an aborted read says nothing', async () => {
    const passkeys = makePasskeys({
      list: vi.fn(() => Promise.reject(apiError({ code: 'internal', message: 'Store failed.' }))),
    });
    const totp = makeTotp({ enabled: vi.fn(() => Promise.reject(apiError({ code: 'aborted' }))) });
    render(<AccountSecurity adapter={makeAdapter({ passkeys, totp })} onSignedOut={vi.fn()} />);
    expect((await screen.findByTestId(ids.error)).textContent).toBe('Store failed.');
    expect(screen.queryByTestId(ids.totpStatus)).toBeNull();
  });
});
