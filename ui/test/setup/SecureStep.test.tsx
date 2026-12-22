// @vitest-environment jsdom
import { expectNoAxeViolations } from '@mustardseednetworks/ui-shared/test/a11y';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import type { PasskeyCapability, TotpCapability } from '../../src/setup/adapter.js';
import { offeredPasskey, SecureStep } from '../../src/setup/SecureStep.js';
import { createPasskeyCredential, supportsPasskeys } from '../../src/webauthn.js';
import { apiError, copy, ids } from './fixtures.js';

vi.mock('../../src/webauthn.js', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../src/webauthn.js')>()),
  createPasskeyCredential: vi.fn(),
  supportsPasskeys: vi.fn(() => true),
}));

const registration = { id: 'cred' } as unknown as RegistrationResponseJSON;
const options = { challenge: 'c' } as unknown as PublicKeyCredentialCreationOptionsJSON;

function totp(overrides: Partial<TotpCapability> = {}): TotpCapability {
  return {
    begin: vi.fn(() => Promise.resolve({ secret: 'JBSWY3DP', uri: 'otpauth://totp/p:admin' })),
    confirm: vi.fn(() => Promise.resolve()),
    ...overrides,
  };
}

function passkey(overrides: Partial<PasskeyCapability> = {}): PasskeyCapability {
  return {
    begin: vi.fn(() => Promise.resolve(options)),
    finish: vi.fn(() => Promise.resolve()),
    ...overrides,
  };
}

const password = 'correct horse';

function renderStep(t?: TotpCapability, p?: PasskeyCapability, passkeyUnsupported = false) {
  const onNext = vi.fn();
  const forgetPassword = vi.fn();
  const view = render(
    <SecureStep
      totp={t}
      passkey={p}
      passkeyUnsupported={passkeyUnsupported}
      password={password}
      forgetPassword={forgetPassword}
      onNext={onNext}
      copy={copy}
      ids={ids}
    />,
  );
  return { ...view, onNext, forgetPassword };
}

beforeEach(() => {
  vi.mocked(createPasskeyCredential).mockResolvedValue(registration);
  vi.mocked(supportsPasskeys).mockReturnValue(true);
});
afterEach(cleanup);

describe('offeredPasskey', () => {
  test('offers the passkey only where the browser can create one', () => {
    const p = passkey();
    expect(offeredPasskey(p)).toBe(p);
    expect(offeredPasskey(undefined)).toBeUndefined();
    vi.mocked(supportsPasskeys).mockReturnValue(false);
    expect(offeredPasskey(p)).toBeUndefined();
  });
});

describe('SecureStep', () => {
  test('offers both factors and Skip', async () => {
    const { container, onNext } = renderStep(totp(), passkey());
    expect(screen.getByTestId(ids.totpStart).dataset.variant).toBe('primary');
    expect(screen.getByTestId(ids.passkeyStart).dataset.variant).toBe('secondary');
    await expectNoAxeViolations(container);
    fireEvent.click(screen.getByTestId(ids.secureSkip));
    expect(onNext).toHaveBeenCalledOnce();
  });

  test('says passkeys are unavailable when the product offers them and the browser cannot', () => {
    renderStep(totp(), undefined, true);
    expect(screen.getByText(copy.secure.passkeyUnsupported)).toBeTruthy();
    expect(screen.queryByTestId(ids.passkeyStart)).toBeNull();
  });

  test('says nothing about passkeys when the product offers none', () => {
    renderStep(totp());
    expect(screen.queryByText(copy.secure.passkeyUnsupported)).toBeNull();
  });

  test('makes the passkey primary when it is the only factor', () => {
    renderStep(undefined, passkey());
    expect(screen.getByTestId(ids.passkeyStart).dataset.variant).toBe('primary');
    expect(screen.queryByTestId(ids.totpStart)).toBeNull();
  });

  test('enrols an authenticator app: secret, QR slot, code, done', async () => {
    const t = totp({ renderQr: (uri) => <img alt="QR code" data-uri={uri} /> });
    const { onNext } = renderStep(t);
    fireEvent.click(screen.getByTestId(ids.totpStart));
    expect((await screen.findByTestId(ids.totpSecret)).textContent).toBe('JBSWY3DP');
    expect(screen.getByAltText('QR code').dataset.uri).toBe('otpauth://totp/p:admin');
    const input = screen.getByTestId(ids.totpCodeInput) as HTMLInputElement;
    expect(input.autocomplete).toBe('one-time-code');
    expect(input.inputMode).toBe('numeric');
    expect((screen.getByTestId(ids.totpConfirm) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.change(input, { target: { value: ' 123456 ' } });
    fireEvent.submit(input);
    expect(await screen.findByText(copy.secure.totpDone)).toBeTruthy();
    expect(screen.queryByText(copy.secure.passkeyRecovers)).toBeNull();
    expect(t.confirm).toHaveBeenCalledWith('123456', expect.any(AbortSignal));
    fireEvent.click(screen.getByTestId(ids.secureContinue));
    expect(onNext).toHaveBeenCalledOnce();
  });

  test('shows only the secret when the product renders no QR code, and can still skip', async () => {
    const { onNext } = renderStep(totp());
    fireEvent.click(screen.getByTestId(ids.totpStart));
    await screen.findByTestId(ids.totpSecret);
    expect(screen.queryByRole('img')).toBeNull();
    fireEvent.click(screen.getByTestId(ids.secureSkip));
    expect(onNext).toHaveBeenCalledOnce();
  });

  test('keeps the code form on a wrong code, with the server message', async () => {
    const t = totp({
      confirm: vi.fn(() =>
        Promise.reject(
          apiError({ code: 'invalid_input', message: 'Wrong code.', hint: 'Check the clock.' }),
        ),
      ),
    });
    renderStep(t);
    fireEvent.click(screen.getByTestId(ids.totpStart));
    fireEvent.change(await screen.findByTestId(ids.totpCodeInput), { target: { value: '000000' } });
    fireEvent.click(screen.getByTestId(ids.totpConfirm));
    expect((await screen.findByTestId(ids.stepError)).textContent).toBe(
      'Wrong code.Check the clock.',
    );
    expect(screen.getByTestId(ids.totpCodeInput)).toBeTruthy();
  });

  test('reports a failed enrolment start as rate limited when it is', async () => {
    renderStep(
      totp({
        begin: vi.fn(() => Promise.reject(apiError({ code: 'rate_limited', retryAfter: 30 }))),
      }),
    );
    fireEvent.click(screen.getByTestId(ids.totpStart));
    expect((await screen.findByTestId(ids.stepError)).textContent).toBe(
      'Too many attempts. Wait 30s.',
    );
    expect(screen.getByTestId(ids.totpStart)).toBeTruthy();
  });

  test('adds a passkey through the browser ceremony', async () => {
    const p = passkey();
    renderStep(undefined, p);
    fireEvent.click(screen.getByTestId(ids.passkeyStart));
    expect(await screen.findByText(copy.secure.passkeyDone)).toBeTruthy();
    expect(screen.getByText(copy.secure.passkeyRecovers)).toBeTruthy();
    expect(createPasskeyCredential).toHaveBeenCalledWith(options, expect.any(AbortSignal));
    expect(p.finish).toHaveBeenCalledWith(registration, expect.any(AbortSignal));
  });

  test.each([
    ['NotAllowedError', copy.secure.passkeyCancelled],
    ['NotSupportedError', copy.secure.passkeyUnsupported],
    ['SecurityError', copy.secure.passkeyNeedsHostName],
  ])('tells a %s ceremony apart from a server failure', async (name, message) => {
    vi.mocked(createPasskeyCredential).mockRejectedValue(new DOMException('x', name));
    const p = passkey();
    renderStep(undefined, p);
    fireEvent.click(screen.getByTestId(ids.passkeyStart));
    expect((await screen.findByTestId(ids.stepError)).textContent).toBe(message);
    expect(p.finish).not.toHaveBeenCalled();
  });

  test('shows a server failure finishing the passkey', async () => {
    renderStep(
      undefined,
      passkey({
        finish: vi.fn(() => Promise.reject(apiError({ code: 'internal', message: 'Not saved.' }))),
      }),
    );
    fireEvent.click(screen.getByTestId(ids.passkeyStart));
    expect((await screen.findByTestId(ids.stepError)).textContent).toBe('Not saved.');
  });

  describe('the claim password', () => {
    test('goes to the authenticator app begin and is forgotten once the code verifies', async () => {
      const t = totp();
      const { forgetPassword } = renderStep(t);
      fireEvent.click(screen.getByTestId(ids.totpStart));
      fireEvent.change(await screen.findByTestId(ids.totpCodeInput), {
        target: { value: '123456' },
      });
      expect(t.begin).toHaveBeenCalledWith(password, expect.any(AbortSignal));
      expect(forgetPassword).not.toHaveBeenCalled();
      fireEvent.click(screen.getByTestId(ids.totpConfirm));
      await screen.findByText(copy.secure.totpDone);
      expect(forgetPassword).toHaveBeenCalledOnce();
    });

    test('goes to the passkey begin and is forgotten once the passkey is saved', async () => {
      const p = passkey();
      const { forgetPassword } = renderStep(undefined, p);
      fireEvent.click(screen.getByTestId(ids.passkeyStart));
      await screen.findByText(copy.secure.passkeyDone);
      expect(p.begin).toHaveBeenCalledWith(password, expect.any(AbortSignal));
      expect(forgetPassword).toHaveBeenCalledOnce();
    });

    test('is forgotten on Skip, before and during an enrolment', async () => {
      const first = renderStep(totp());
      fireEvent.click(screen.getByTestId(ids.secureSkip));
      expect(first.forgetPassword).toHaveBeenCalledOnce();
      expect(first.onNext).toHaveBeenCalledOnce();
      cleanup();
      const second = renderStep(totp());
      fireEvent.click(screen.getByTestId(ids.totpStart));
      await screen.findByTestId(ids.totpCodeInput);
      fireEvent.click(screen.getByTestId(ids.secureSkip));
      expect(second.forgetPassword).toHaveBeenCalledOnce();
    });

    test('is kept for a retry after a failed begin, a wrong code or a cancelled ceremony', async () => {
      const begin = vi
        .fn<TotpCapability['begin']>()
        .mockRejectedValueOnce(apiError({ code: 'internal', message: 'Try again.' }))
        .mockResolvedValue({ secret: 'JBSWY3DP', uri: 'otpauth://totp/p:admin' });
      const confirm = vi.fn(() => Promise.reject(apiError({ code: 'invalid_input' })));
      const t = totp({ begin, confirm });
      const { forgetPassword } = renderStep(t);
      fireEvent.click(screen.getByTestId(ids.totpStart));
      await screen.findByTestId(ids.stepError);
      fireEvent.click(screen.getByTestId(ids.totpStart));
      fireEvent.change(await screen.findByTestId(ids.totpCodeInput), {
        target: { value: '000000' },
      });
      fireEvent.click(screen.getByTestId(ids.totpConfirm));
      await vi.waitFor(() => expect(confirm).toHaveBeenCalledOnce());
      await screen.findByTestId(ids.stepError);
      expect(begin.mock.calls.map(([sent]) => sent)).toEqual([password, password]);
      cleanup();

      vi.mocked(createPasskeyCredential).mockRejectedValueOnce(
        new DOMException('x', 'NotAllowedError'),
      );
      const p = passkey();
      const view = renderStep(undefined, p);
      fireEvent.click(screen.getByTestId(ids.passkeyStart));
      await screen.findByText(copy.secure.passkeyCancelled);
      fireEvent.click(screen.getByTestId(ids.passkeyStart));
      await screen.findByText(copy.secure.passkeyDone);
      expect(vi.mocked(p.begin).mock.calls.map(([sent]) => sent)).toEqual([password, password]);
      expect(forgetPassword).not.toHaveBeenCalled();
      expect(view.forgetPassword).toHaveBeenCalledOnce();
    });
  });
});
