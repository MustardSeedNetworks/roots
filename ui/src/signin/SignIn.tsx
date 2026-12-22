// Sign-in: username and password, the authenticator-app code when the server
// asks for one, and a passkey when the product has them.
import { Alert } from '@mustardseednetworks/ui-shared/Alert';
import { Button } from '@mustardseednetworks/ui-shared/Button';
import { Card } from '@mustardseednetworks/ui-shared/Card';
import { FormField } from '@mustardseednetworks/ui-shared/FormField';
import { Input } from '@mustardseednetworks/ui-shared/Input';
import { type FormEvent, useLayoutEffect, useRef, useState } from 'react';
import { type ApiError, toApiError } from '../errors.js';
import { useUnmountSignal } from '../setup/useUnmountSignal.js';
import { getPasskeyCredential, isWrongPasskeyHost, supportsPasskeys } from '../webauthn.js';
import type { SignInCopy, SignInProps } from './adapter.js';

type Phase = { kind: 'password' } | { kind: 'totp'; challenge: string };
type Field = 'username' | 'password' | 'code';

function failureText(error: ApiError, copy: SignInCopy, wrong: string): string {
  if (error.code === 'rate_limited') return copy.rateLimited(error.retryAfter);
  if (error.code === 'unauthenticated') return wrong;
  return error.message;
}

export function SignIn({ adapter, onSignedIn, onForgotPassword, notice, extras }: SignInProps) {
  const { copy, testIds: ids } = adapter;
  const unmountSignal = useUnmountSignal();
  const [phase, setPhase] = useState<Phase>({ kind: 'password' });
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [code, setCode] = useState('');
  const [missing, setMissing] = useState<Partial<Record<Field, string | undefined>>>({});
  const [failure, setFailure] = useState<string | undefined>();
  const [busy, setBusy] = useState(false);
  const heading = useRef<HTMLHeadingElement>(null);
  const passwordInput = useRef<HTMLInputElement>(null);
  const [focusRequest, setFocusRequest] = useState<{ target: 'heading' | 'password' }>();
  const passkey = adapter.passkey !== undefined && supportsPasskeys() ? adapter.passkey : undefined;

  // A phase change moves focus to the heading, so it is announced, or to the
  // password field when that is what the operator must fill in next. A layout
  // effect, as in useHeadingFocus: the phase changes after a request resolves,
  // outside any event, and a passive effect would leave focus on body a task.
  useLayoutEffect(() => {
    if (focusRequest === undefined) return;
    (focusRequest.target === 'password' ? passwordInput : heading).current?.focus();
  }, [focusRequest]);
  const goTo = (next: Phase, target: 'heading' | 'password' = 'heading') => {
    setPhase(next);
    setFocusRequest({ target });
  };

  const run = async (work: () => Promise<void>) => {
    setBusy(true);
    setFailure(undefined);
    try {
      await work();
    } finally {
      setBusy(false);
    }
  };

  const submitPassword = (event: FormEvent) => {
    event.preventDefault();
    const empty: Partial<Record<Field, string | undefined>> = {};
    if (username.trim() === '') empty.username = copy.required;
    if (password === '') empty.password = copy.required;
    setMissing(empty);
    if (Object.keys(empty).length > 0) return;
    void run(async () => {
      try {
        const result = await adapter.password({ username, password }, unmountSignal());
        setPassword('');
        if (result.status === 'signed-in') {
          onSignedIn();
        } else {
          setCode('');
          goTo({ kind: 'totp', challenge: result.challenge });
        }
      } catch (err) {
        const error = toApiError(err);
        if (error.code === 'aborted') return;
        setPassword('');
        setFailure(failureText(error, copy, copy.invalid));
      }
    });
  };

  const submitCode = (challenge: string) => (event: FormEvent) => {
    event.preventDefault();
    if (code.trim() === '') {
      setMissing({ code: copy.required });
      return;
    }
    setMissing({});
    void run(async () => {
      try {
        await adapter.totp({ challenge, code: code.trim() }, unmountSignal());
        setCode('');
        onSignedIn();
      } catch (err) {
        const error = toApiError(err);
        if (error.code === 'aborted') return;
        setCode('');
        // Every redeemed challenge is spent, so a wrong code needs the
        // password again: one password buys one guess.
        if (error.code === 'unauthenticated' && error.field === 'code') {
          setPassword('');
          goTo({ kind: 'password' }, 'password');
          setFailure(copy.totpInvalid);
        } else if (error.code === 'unauthenticated') {
          goTo({ kind: 'password' });
          setFailure(copy.totpExpired);
        } else {
          setFailure(failureText(error, copy, copy.totpInvalid));
        }
      }
    });
  };

  const signInWithPasskey = (flow: NonNullable<typeof passkey>) => {
    void run(async () => {
      try {
        const options = await flow.begin(unmountSignal());
        const credential = await getPasskeyCredential(options, unmountSignal());
        await flow.finish(credential, unmountSignal());
        onSignedIn();
      } catch (err) {
        // Cancelled, timed out and "no passkey for this site" all arrive as NotAllowedError.
        if (err instanceof DOMException && err.name === 'NotAllowedError') {
          setFailure(copy.passkeyCancelled);
          return;
        }
        if (isWrongPasskeyHost(err)) {
          setFailure(copy.passkeyNeedsHostName);
          return;
        }
        const error = toApiError(err);
        if (error.code === 'aborted') return;
        setFailure(failureText(error, copy, copy.passkeyUnknown));
      }
    });
  };

  return (
    <div data-testid={ids.page}>
      <Card padding="lg">
        <section aria-labelledby={`${ids.heading}-title`} className="flex flex-col gap-4">
          <h2
            ref={heading}
            id={`${ids.heading}-title`}
            tabIndex={-1}
            data-testid={ids.heading}
            className="text-lg font-semibold text-text-primary focus:outline-none"
          >
            {phase.kind === 'password' ? copy.title : copy.totpTitle}
          </h2>
          {notice !== undefined && phase.kind === 'password' ? (
            <Alert tone="info" data-testid={ids.notice}>
              {notice}
            </Alert>
          ) : null}
          {phase.kind === 'password' ? (
            <form noValidate onSubmit={submitPassword} className="flex flex-col gap-4">
              <FormField label={copy.username} required error={missing.username}>
                {(control) => (
                  <Input
                    {...control}
                    data-testid={ids.usernameInput}
                    autoComplete="username webauthn"
                    autoCapitalize="none"
                    spellCheck={false}
                    value={username}
                    onChange={(e) => {
                      setMissing((m) => ({ ...m, username: undefined }));
                      setUsername(e.target.value);
                    }}
                  />
                )}
              </FormField>
              <FormField label={copy.password} required error={missing.password}>
                {(control) => (
                  <Input
                    {...control}
                    ref={passwordInput}
                    type="password"
                    data-testid={ids.passwordInput}
                    autoComplete="current-password"
                    value={password}
                    onChange={(e) => {
                      setMissing((m) => ({ ...m, password: undefined }));
                      setPassword(e.target.value);
                    }}
                  />
                )}
              </FormField>
              <div className="flex flex-wrap items-center gap-3">
                <Button type="submit" variant="primary" loading={busy} data-testid={ids.submit}>
                  {copy.submit}
                </Button>
                {passkey ? (
                  <Button
                    variant="secondary"
                    disabled={busy}
                    onClick={() => signInWithPasskey(passkey)}
                    data-testid={ids.passkey}
                  >
                    {copy.passkey}
                  </Button>
                ) : null}
              </div>
              {onForgotPassword ? (
                <div>
                  <Button
                    variant="link"
                    disabled={busy}
                    onClick={onForgotPassword}
                    data-testid={ids.forgotPassword}
                  >
                    {copy.forgotPassword}
                  </Button>
                </div>
              ) : null}
            </form>
          ) : (
            <form noValidate onSubmit={submitCode(phase.challenge)} className="flex flex-col gap-4">
              <p className="text-sm text-text-secondary">{copy.totpIntro}</p>
              <FormField label={copy.totpCode} required error={missing.code}>
                {(control) => (
                  <Input
                    {...control}
                    data-testid={ids.totpCodeInput}
                    autoComplete="one-time-code"
                    inputMode="numeric"
                    spellCheck={false}
                    value={code}
                    onChange={(e) => {
                      setMissing({});
                      setCode(e.target.value);
                    }}
                  />
                )}
              </FormField>
              <div className="flex flex-wrap gap-3">
                <Button type="submit" variant="primary" loading={busy} data-testid={ids.totpSubmit}>
                  {copy.totpSubmit}
                </Button>
                <Button
                  variant="link"
                  disabled={busy}
                  onClick={() => {
                    setCode('');
                    setFailure(undefined);
                    goTo({ kind: 'password' });
                  }}
                  data-testid={ids.totpBack}
                >
                  {copy.totpBack}
                </Button>
              </div>
            </form>
          )}
          {failure !== undefined ? (
            <Alert tone="error" data-testid={ids.error}>
              {failure}
            </Alert>
          ) : null}
          {phase.kind === 'password' ? extras : null}
        </section>
      </Card>
    </div>
  );
}
