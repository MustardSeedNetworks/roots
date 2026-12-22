// @vitest-environment jsdom
import { expectNoAxeViolations } from '@mustardseednetworks/ui-shared/test/a11y';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { StrictMode } from 'react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import type { SetupStatus } from '../../src/firstrun.js';
import type { SetupAdapter, TotpCapability } from '../../src/setup/adapter.js';
import { SetupWizard } from '../../src/setup/SetupWizard.js';
import { supportsPasskeys } from '../../src/webauthn.js';
import { apiError, copy, ids, makeAdapter, pending, readinessFixtures } from './fixtures.js';

vi.mock('../../src/webauthn.js', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../src/webauthn.js')>()),
  createPasskeyCredential: vi.fn(),
  supportsPasskeys: vi.fn(() => true),
}));

afterEach(() => {
  cleanup();
  vi.mocked(supportsPasskeys).mockReturnValue(true);
});

function fullAdapter(overrides: Partial<SetupAdapter> = {}) {
  return makeAdapter({
    totp: { begin: vi.fn(), confirm: vi.fn() },
    readiness: { load: vi.fn(() => Promise.resolve(readinessFixtures.ready)), approve: vi.fn() },
    productSteps: [
      {
        id: 'snmp',
        title: 'SNMP',
        render: (next) => (
          <button type="button" onClick={next}>
            Save SNMP
          </button>
        ),
      },
    ],
    ...overrides,
  });
}

async function fillAccount(password = 'correct horse') {
  fireEvent.change(await screen.findByTestId(ids.codeInput), { target: { value: ' c0de ' } });
  fireEvent.change(screen.getByTestId(ids.passwordInput), { target: { value: password } });
  fireEvent.click(screen.getByTestId(ids.accountContinue));
}

function heading() {
  return screen.getByTestId(ids.stepHeading);
}

describe('SetupWizard status', () => {
  test('shows loading, then the account step with the server defaults', async () => {
    render(<SetupWizard adapter={makeAdapter()} />);
    expect(screen.getByTestId(ids.loading).textContent).toBe(copy.loading);
    expect(((await screen.findByTestId(ids.usernameInput)) as HTMLInputElement).value).toBe(
      'admin',
    );
    expect(heading().textContent).toBe(copy.account.title);
    expect(document.activeElement).not.toBe(heading());
  });

  test('renders the setup-code-unavailable 503 with its message and hint, and Retry re-requests status', async () => {
    const status = vi
      .fn<SetupAdapter['status']>()
      .mockRejectedValueOnce(
        apiError({
          code: 'unavailable',
          status: 503,
          message: 'The setup code could not be written.',
          hint: 'Fix the permissions of /var/lib/p/setup, then retry.',
        }),
      )
      .mockResolvedValueOnce(pending);
    const { container } = render(<SetupWizard adapter={makeAdapter({ status })} />);
    const alert = await screen.findByTestId(ids.statusError);
    expect(alert.textContent).toContain(copy.statusErrorTitle);
    expect(alert.textContent).toContain('The setup code could not be written.');
    expect(alert.textContent).toContain('Fix the permissions of /var/lib/p/setup, then retry.');
    await expectNoAxeViolations(container);
    fireEvent.click(screen.getByTestId(ids.retry));
    expect(await screen.findByTestId(ids.usernameInput)).toBeTruthy();
    expect(status).toHaveBeenCalledTimes(2);
  });

  test('a failed Retry keeps the failure on screen and focus on Retry; a recovered one focuses the first heading', async () => {
    let settle: { resolve: (s: SetupStatus) => void; reject: (e: unknown) => void } = {
      resolve: () => {},
      reject: () => {},
    };
    const status = vi
      .fn<SetupAdapter['status']>()
      .mockRejectedValueOnce(apiError({ code: 'unavailable', message: 'Unavailable.' }))
      .mockImplementation(
        () =>
          new Promise<SetupStatus>((resolve, reject) => {
            settle = { resolve, reject };
          }),
      );
    render(<SetupWizard adapter={makeAdapter({ status })} />);
    const retryButton = await screen.findByTestId(ids.retry);
    retryButton.focus();
    fireEvent.click(retryButton);
    expect(screen.getByTestId(ids.loading).textContent).toBe(copy.loading);
    settle.reject(apiError({ code: 'unavailable', message: 'Still unavailable.' }));
    await vi.waitFor(() =>
      expect(screen.getByTestId(ids.statusError).textContent).toContain('Still unavailable.'),
    );
    expect(screen.queryByTestId(ids.loading)).toBeNull();
    expect(document.activeElement).toBe(screen.getByTestId(ids.retry));
    fireEvent.click(screen.getByTestId(ids.retry));
    settle.resolve(pending);
    await screen.findByTestId(ids.usernameInput);
    expect(document.activeElement).toBe(heading());
  });

  test('a rate-limited status says so', async () => {
    const status = vi.fn(() => Promise.reject(apiError({ code: 'rate_limited' })));
    render(<SetupWizard adapter={makeAdapter({ status })} />);
    expect((await screen.findByTestId(ids.statusError)).textContent).toContain(
      'Too many attempts.',
    );
  });

  test('hands a claimed install back to the product', async () => {
    const adapter = makeAdapter({ status: vi.fn(() => Promise.resolve({ needsSetup: false })) });
    render(<SetupWizard adapter={adapter} />);
    await vi.waitFor(() => expect(adapter.onAlreadySetUp).toHaveBeenCalledOnce());
  });

  test('drops a status that arrives after unmount', async () => {
    let resolve: (s: SetupStatus) => void = () => {};
    const adapter = makeAdapter({
      status: vi.fn(
        () =>
          new Promise<SetupStatus>((r) => {
            resolve = r;
          }),
      ),
    });
    const { unmount } = render(<SetupWizard adapter={adapter} />);
    unmount();
    resolve({ needsSetup: false });
    await Promise.resolve();
    expect(adapter.onAlreadySetUp).not.toHaveBeenCalled();
  });

  test('drops a failure that arrives after unmount', async () => {
    let reject: (e: unknown) => void = () => {};
    const adapter = makeAdapter({
      status: vi.fn(
        () =>
          new Promise<SetupStatus>((_r, j) => {
            reject = j;
          }),
      ),
    });
    const { unmount } = render(<SetupWizard adapter={adapter} />);
    unmount();
    reject(new Error('gone'));
    await Promise.resolve();
    expect(vi.mocked(adapter.status).mock.calls[0]?.[0].aborted).toBe(true);
  });
});

describe('SetupWizard flow', () => {
  test('walks every step, claims with the update choice, and moves focus to each heading', async () => {
    const adapter = fullAdapter();
    const { container } = render(<SetupWizard adapter={adapter} />);
    await fillAccount();

    expect(heading().textContent).toBe(copy.updates.title);
    expect(document.activeElement).toBe(heading());
    expect(screen.getByText('Step 2 of 5')).toBeTruthy();
    const current = screen.getByTestId(ids.progress).querySelector('[aria-current="step"]');
    expect(current?.textContent).toBe(copy.updates.title);
    await expectNoAxeViolations(container);
    fireEvent.click(screen.getByTestId(ids.updatesOff));
    fireEvent.click(screen.getByTestId(ids.updatesSubmit));

    expect(await screen.findByTestId(ids.totpStart)).toBeTruthy();
    expect(adapter.complete).toHaveBeenCalledWith(
      { code: 'c0de', username: 'admin', password: 'correct horse', updates: 'off' },
      expect.any(AbortSignal),
    );
    expect(document.activeElement).toBe(heading());
    fireEvent.click(screen.getByTestId(ids.secureSkip));

    fireEvent.click(await screen.findByTestId(ids.readinessContinue));
    expect(heading().textContent).toBe('SNMP');
    fireEvent.click(screen.getByRole('button', { name: 'Save SNMP' }));
    expect(adapter.onComplete).toHaveBeenCalledWith('signed-in');
  });

  // The claim resolves outside any React event, so the step change is a
  // default-priority render whose passive effects run in a later task. Focus
  // must move in the commit that shows the step: an observer of that commit
  // (a screen reader, findBy) must never see focus on body.
  test('focus is on the new heading in the commit that shows a step after the claim', async () => {
    const { container } = render(<SetupWizard adapter={fullAdapter()} />);
    await fillAccount();
    let focusedWhenShown: Element | null | undefined;
    const observer = new MutationObserver(() => {
      const shown = container.querySelector(`[data-testid="${ids.stepHeading}"]`);
      if (focusedWhenShown === undefined && shown?.textContent === copy.secure.title) {
        focusedWhenShown = document.activeElement;
      }
    });
    observer.observe(container, { childList: true, subtree: true });
    fireEvent.click(screen.getByTestId(ids.updatesSubmit));
    await screen.findByTestId(ids.totpStart);
    observer.disconnect();
    expect(focusedWhenShown).toBe(heading());
  });

  test('a product that rebuilds its adapter after the claim keeps the wizard going', async () => {
    const first = fullAdapter();
    const { rerender } = render(<SetupWizard adapter={first} />);
    await fillAccount();
    fireEvent.click(screen.getByTestId(ids.updatesSubmit));
    await screen.findByTestId(ids.totpStart);
    const rebuilt = fullAdapter({ status: vi.fn(() => Promise.resolve({ needsSetup: false })) });
    rerender(<SetupWizard adapter={rebuilt} />);
    await Promise.resolve();
    expect(screen.getByTestId(ids.totpStart)).toBeTruthy();
    expect(first.status).toHaveBeenCalledOnce();
    expect(rebuilt.status).not.toHaveBeenCalled();
    expect(rebuilt.onAlreadySetUp).not.toHaveBeenCalled();
  });

  test('hands the claim password to the factor begin and never stores or shows it', async () => {
    const setItem = vi.spyOn(Storage.prototype, 'setItem');
    const pushState = vi.spyOn(window.history, 'pushState');
    const replaceState = vi.spyOn(window.history, 'replaceState');
    const href = window.location.href;
    const begin = vi.fn<TotpCapability['begin']>(() =>
      Promise.resolve({ secret: 'JBSWY3DP', uri: 'otpauth://totp/p:admin' }),
    );
    const { container, unmount } = render(
      <SetupWizard adapter={fullAdapter({ totp: { begin, confirm: vi.fn() } })} />,
    );
    await fillAccount('claim secret 1');
    fireEvent.click(screen.getByTestId(ids.updatesSubmit));
    fireEvent.click(await screen.findByTestId(ids.totpStart));
    await screen.findByTestId(ids.totpCodeInput);
    expect(begin).toHaveBeenCalledWith('claim secret 1', expect.any(AbortSignal));
    const inputs = [...container.querySelectorAll('input')].map((input) => input.value);
    expect(inputs).not.toContain('claim secret 1');
    expect(container.innerHTML).not.toContain('claim secret 1');
    unmount();
    expect(setItem).not.toHaveBeenCalled();
    expect(pushState).not.toHaveBeenCalled();
    expect(replaceState).not.toHaveBeenCalled();
    expect(window.location.href).toBe(href);
    expect(document.cookie).not.toContain('claim secret 1');
    for (const spy of [setItem, pushState, replaceState]) spy.mockRestore();
  });

  test('keeps no password when the claim leaves no session', async () => {
    const begin = vi.fn<TotpCapability['begin']>();
    const adapter = fullAdapter({
      complete: vi.fn(() => Promise.resolve('claimed' as const)),
      totp: { begin, confirm: vi.fn() },
    });
    render(<SetupWizard adapter={adapter} />);
    await fillAccount();
    fireEvent.click(screen.getByTestId(ids.updatesSubmit));
    await vi.waitFor(() => expect(adapter.onComplete).toHaveBeenCalledWith('claimed'));
    expect(begin).not.toHaveBeenCalled();
  });

  test('says passkeys are unavailable only when the product offers them', async () => {
    vi.mocked(supportsPasskeys).mockReturnValue(false);
    render(
      <SetupWizard
        adapter={makeAdapter({
          totp: { begin: vi.fn(), confirm: vi.fn() },
          passkey: { begin: vi.fn(), finish: vi.fn() },
        })}
      />,
    );
    await fillAccount();
    fireEvent.click(screen.getByTestId(ids.updatesSubmit));
    expect(await screen.findByText(copy.secure.passkeyUnsupported)).toBeTruthy();
  });

  test('defaults to On and honours a server default of Off', async () => {
    render(
      <SetupWizard
        adapter={makeAdapter({
          status: () => Promise.resolve({ ...pending, defaultUpdates: 'off' }),
        })}
      />,
    );
    await fillAccount();
    expect((screen.getByTestId(ids.updatesOff) as HTMLInputElement).checked).toBe(true);
    cleanup();
    const { defaultUpdates: _omit, ...noDefault } = pending;
    render(<SetupWizard adapter={makeAdapter({ status: () => Promise.resolve(noDefault) })} />);
    await fillAccount();
    expect((screen.getByTestId(ids.updatesOn) as HTMLInputElement).checked).toBe(true);
  });

  test('ends at the claim when the product offers nothing after it', async () => {
    vi.mocked(supportsPasskeys).mockReturnValue(false);
    const adapter = makeAdapter({ passkey: { begin: vi.fn(), finish: vi.fn() } });
    render(<SetupWizard adapter={adapter} />);
    await fillAccount();
    expect(screen.getByText('Step 2 of 2')).toBeTruthy();
    fireEvent.click(screen.getByTestId(ids.updatesSubmit));
    await vi.waitFor(() => expect(adapter.onComplete).toHaveBeenCalledWith('signed-in'));
  });

  test('ends at the claim when no session came with it', async () => {
    const adapter = fullAdapter({ complete: vi.fn(() => Promise.resolve('claimed' as const)) });
    render(<SetupWizard adapter={adapter} />);
    await fillAccount();
    fireEvent.click(screen.getByTestId(ids.updatesSubmit));
    await vi.waitFor(() => expect(adapter.onComplete).toHaveBeenCalledWith('claimed'));
    expect(screen.queryByTestId(ids.totpStart)).toBeNull();
  });

  test('Back returns to the account with the values kept', async () => {
    render(<SetupWizard adapter={makeAdapter()} />);
    await fillAccount();
    fireEvent.click(screen.getByTestId(ids.updatesBack));
    expect(((await screen.findByTestId(ids.codeInput)) as HTMLInputElement).value).toBe(' c0de ');
    expect(document.activeElement).toBe(heading());
  });
});

describe('SetupWizard claim failures', () => {
  test('a refused link code reopens the code field on the account step', async () => {
    const complete = vi.fn(() =>
      Promise.reject(
        apiError({ code: 'invalid_input', field: 'code', message: 'The code has expired.' }),
      ),
    );
    render(
      <StrictMode>
        <SetupWizard adapter={makeAdapter({ complete })} code="from-link" />
      </StrictMode>,
    );
    expect(await screen.findByText(copy.account.codeFromLink)).toBeTruthy();
    fireEvent.change(screen.getByTestId(ids.passwordInput), { target: { value: 'pw' } });
    fireEvent.click(screen.getByTestId(ids.accountContinue));
    fireEvent.click(screen.getByTestId(ids.updatesSubmit));
    const code = await screen.findByTestId(ids.codeInput);
    expect(complete).toHaveBeenCalledWith(
      expect.objectContaining({ code: 'from-link' }),
      expect.any(AbortSignal),
    );
    expect(code.getAttribute('aria-invalid')).toBe('true');
    expect(screen.getByRole('alert').textContent).toBe('The code has expired.');
    expect(heading().textContent).toBe(copy.account.title);
  });

  test('a refused code re-reads its expiry and keeps the update choice', async () => {
    const status = vi
      .fn<SetupAdapter['status']>()
      .mockResolvedValueOnce(pending)
      .mockResolvedValueOnce({
        ...pending,
        expiresAt: '2026-12-19T12:45:00Z',
        defaultUpdates: 'on',
      });
    const complete = vi.fn(() =>
      Promise.reject(apiError({ code: 'invalid_input', field: 'code', message: 'Expired.' })),
    );
    render(<SetupWizard adapter={makeAdapter({ status, complete })} />);
    await fillAccount();
    fireEvent.click(screen.getByTestId(ids.updatesOff));
    fireEvent.click(screen.getByTestId(ids.updatesSubmit));
    expect(await screen.findByText('Code expires 2026-12-19T12:45:00.000Z')).toBeTruthy();
    expect(status).toHaveBeenCalledTimes(2);
    fireEvent.click(screen.getByTestId(ids.accountContinue));
    expect((screen.getByTestId(ids.updatesOff) as HTMLInputElement).checked).toBe(true);
  });

  test('a failed re-read after a refused code keeps the account step', async () => {
    const status = vi
      .fn<SetupAdapter['status']>()
      .mockResolvedValueOnce(pending)
      .mockRejectedValueOnce(apiError({ code: 'network' }));
    const complete = vi.fn(() =>
      Promise.reject(apiError({ code: 'invalid_input', field: 'code', message: 'Expired.' })),
    );
    render(<SetupWizard adapter={makeAdapter({ status, complete })} />);
    await fillAccount();
    fireEvent.click(screen.getByTestId(ids.updatesSubmit));
    expect(await screen.findByText('Expired.')).toBeTruthy();
    await vi.waitFor(() => expect(status).toHaveBeenCalledTimes(2));
    expect(screen.queryByTestId(ids.statusError)).toBeNull();
    expect(screen.getByText('Code expires 2026-12-19T12:15:00.000Z')).toBeTruthy();
  });

  test('a re-read that finds setup done hands over to the product', async () => {
    const status = vi
      .fn<SetupAdapter['status']>()
      .mockResolvedValueOnce(pending)
      .mockResolvedValueOnce({ needsSetup: false });
    const complete = vi.fn(() =>
      Promise.reject(apiError({ code: 'invalid_input', field: 'code', message: 'Expired.' })),
    );
    const adapter = makeAdapter({ status, complete });
    render(<SetupWizard adapter={adapter} />);
    await fillAccount();
    fireEvent.click(screen.getByTestId(ids.updatesSubmit));
    await vi.waitFor(() => expect(adapter.onAlreadySetUp).toHaveBeenCalledOnce());
  });

  test('a re-read still pending when the wizard unmounts is dropped', async () => {
    let resolveReread: (status: SetupStatus) => void = () => {};
    const status = vi
      .fn<SetupAdapter['status']>()
      .mockResolvedValueOnce(pending)
      .mockReturnValueOnce(
        new Promise((resolve) => {
          resolveReread = resolve;
        }),
      );
    const complete = vi.fn(() =>
      Promise.reject(apiError({ code: 'invalid_input', field: 'code', message: 'Expired.' })),
    );
    const adapter = makeAdapter({ status, complete });
    const { unmount } = render(<SetupWizard adapter={adapter} />);
    await fillAccount();
    fireEvent.click(screen.getByTestId(ids.updatesSubmit));
    await vi.waitFor(() => expect(status).toHaveBeenCalledTimes(2));
    unmount();
    resolveReread({ needsSetup: false });
    await Promise.resolve();
    expect(adapter.onAlreadySetUp).not.toHaveBeenCalled();
  });

  test('a refused password goes back to its field', async () => {
    const complete = vi.fn(() =>
      Promise.reject(apiError({ code: 'invalid_input', field: 'password', message: 'Too short.' })),
    );
    render(<SetupWizard adapter={makeAdapter({ complete })} />);
    await fillAccount();
    fireEvent.click(screen.getByTestId(ids.updatesSubmit));
    expect((await screen.findByRole('alert')).textContent).toBe('Too short.');
    expect(screen.getByTestId(ids.passwordInput).getAttribute('aria-invalid')).toBe('true');
  });

  test('any other failure stays on the updates step, rate limit included', async () => {
    const complete = vi.fn(() =>
      Promise.reject(apiError({ code: 'rate_limited', retryAfter: 60, hint: 'Wait.' })),
    );
    render(<SetupWizard adapter={makeAdapter({ complete })} />);
    await fillAccount();
    fireEvent.click(screen.getByTestId(ids.updatesSubmit));
    expect((await screen.findByTestId(ids.stepError)).textContent).toBe(
      'Too many attempts. Wait 60s.Wait.',
    );
    expect(heading().textContent).toBe(copy.updates.title);
  });

  test('a failure on an unknown field stays on the updates step', async () => {
    const complete = vi.fn(() =>
      Promise.reject(apiError({ code: 'invalid_input', field: 'updates', message: 'Bad choice.' })),
    );
    render(<SetupWizard adapter={makeAdapter({ complete })} />);
    await fillAccount();
    fireEvent.click(screen.getByTestId(ids.updatesSubmit));
    expect((await screen.findByTestId(ids.stepError)).textContent).toBe('Bad choice.');
  });
});
