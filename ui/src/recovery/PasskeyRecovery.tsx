// "Forgot password" for an account with a passkey (roots pkg/recovery): the
// passkey proves the account, the proof earns a five-minute single-use grant,
// and the grant sets the new password. The grant lives in this component's
// state only, and the password leaves memory once it is saved.
import { Alert } from '@mustardseednetworks/ui-shared/Alert';
import { Button } from '@mustardseednetworks/ui-shared/Button';
import { Card } from '@mustardseednetworks/ui-shared/Card';
import { FormField } from '@mustardseednetworks/ui-shared/FormField';
import { Input } from '@mustardseednetworks/ui-shared/Input';
import { type FormEvent, useEffect, useRef, useState } from 'react';
import { type ApiError, toApiError } from '../errors.js';
import type { PasskeyRecoveryGrant } from '../firstrun.js';
import { errorText } from '../setup/StepFrame.js';
import { useUnmountSignal } from '../setup/useUnmountSignal.js';
import { getPasskeyCredential, isWrongPasskeyHost, supportsPasskeys } from '../webauthn.js';
import type { PasskeyRecoveryAdapter } from './adapter.js';

export interface PasskeyRecoveryProps {
  adapter: PasskeyRecoveryAdapter;
}

type Phase =
  | { kind: 'start' }
  | { kind: 'password'; grant: PasskeyRecoveryGrant }
  | { kind: 'done' };

type Failure = { message: string; hint?: string };

export function PasskeyRecovery({ adapter }: PasskeyRecoveryProps) {
  const { copy, testIds: ids } = adapter;
  const unmountSignal = useUnmountSignal();
  const [phase, setPhase] = useState<Phase>({ kind: 'start' });
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Failure | undefined>();
  const [password, setPassword] = useState('');
  const [passwordError, setPasswordError] = useState<string | undefined>();
  const heading = useRef<HTMLHeadingElement>(null);
  const [focusRequests, setFocusRequests] = useState(0);
  const supported = supportsPasskeys();

  // A phase change moves focus to the heading, so it is announced.
  useEffect(() => {
    if (focusRequests > 0) heading.current?.focus();
  }, [focusRequests]);
  const goTo = (next: Phase) => {
    setPhase(next);
    setFocusRequests((n) => n + 1);
  };

  const fail = (error: ApiError) => {
    if (error.code === 'aborted') return;
    const message = errorText(error, copy);
    setFailure(error.hint === undefined ? { message } : { message, hint: error.hint });
  };

  const restart = () => {
    setPassword('');
    setPasswordError(undefined);
    setFailure({ message: copy.grantExpired });
    goTo({ kind: 'start' });
  };

  const prove = async () => {
    setBusy(true);
    setFailure(undefined);
    try {
      const options = await adapter.begin(unmountSignal());
      const credential = await getPasskeyCredential(options, unmountSignal());
      goTo({ kind: 'password', grant: await adapter.finish(credential, unmountSignal()) });
    } catch (err) {
      // A cancelled prompt, a timed-out one and a browser with no passkey for
      // this site all arrive as NotAllowedError; the copy covers all three.
      if (err instanceof DOMException && err.name === 'NotAllowedError') {
        setFailure({ message: copy.cancelled });
      } else if (isWrongPasskeyHost(err)) {
        setFailure({ message: copy.needsHostName });
      } else if (err instanceof DOMException && err.name === 'NotSupportedError') {
        setFailure({ message: copy.unsupported });
      } else {
        const error = toApiError(err);
        if (error.code === 'unauthenticated') setFailure({ message: copy.noPasskey });
        else fail(error);
      }
    } finally {
      setBusy(false);
    }
  };

  const save = (grant: PasskeyRecoveryGrant) => async (event: FormEvent) => {
    event.preventDefault();
    if (password === '') {
      setPasswordError(copy.required);
      return;
    }
    if (Date.now() >= Date.parse(grant.expiresAt)) {
      restart();
      return;
    }
    setBusy(true);
    setFailure(undefined);
    setPasswordError(undefined);
    try {
      await adapter.complete({ grant: grant.grant, password }, unmountSignal());
      setPassword('');
      goTo({ kind: 'done' });
    } catch (err) {
      const error = toApiError(err);
      if (error.code === 'unauthenticated') restart();
      else if (error.field === 'password') setPasswordError(errorText(error, copy));
      else fail(error);
    } finally {
      setBusy(false);
    }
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
            {copy.title}
          </h2>
          {phase.kind === 'start' ? (
            <>
              <p className="text-sm text-text-secondary">
                {supported ? copy.intro : copy.unsupported}
              </p>
              <div className="flex flex-wrap gap-3">
                {supported ? (
                  <Button
                    variant="primary"
                    loading={busy}
                    onClick={() => void prove()}
                    data-testid={ids.start}
                  >
                    {copy.start}
                  </Button>
                ) : null}
                <Button
                  variant="ghost"
                  disabled={busy}
                  onClick={adapter.onSignIn}
                  data-testid={ids.cancel}
                >
                  {copy.cancel}
                </Button>
              </div>
            </>
          ) : null}
          {phase.kind === 'password' ? (
            <form noValidate onSubmit={save(phase.grant)} className="flex flex-col gap-4">
              <FormField
                label={copy.password}
                required
                hint={copy.passwordHint}
                error={passwordError}
              >
                {(control) => (
                  <Input
                    {...control}
                    type="password"
                    data-testid={ids.passwordInput}
                    autoComplete="new-password"
                    value={password}
                    onChange={(e) => {
                      setPasswordError(undefined);
                      setPassword(e.target.value);
                    }}
                  />
                )}
              </FormField>
              <div className="flex flex-wrap gap-3">
                <Button type="submit" variant="primary" loading={busy} data-testid={ids.submit}>
                  {copy.submit}
                </Button>
                <Button
                  variant="ghost"
                  disabled={busy}
                  onClick={adapter.onSignIn}
                  data-testid={ids.cancel}
                >
                  {copy.cancel}
                </Button>
              </div>
            </form>
          ) : null}
          {phase.kind === 'done' ? (
            <>
              <Alert tone="success" data-testid={ids.done}>
                {copy.done}
              </Alert>
              <div>
                <Button variant="primary" onClick={adapter.onSignIn} data-testid={ids.signIn}>
                  {copy.signIn}
                </Button>
              </div>
            </>
          ) : null}
          {failure ? (
            <Alert tone="error" data-testid={ids.error}>
              <p>{failure.message}</p>
              {failure.hint ? <p>{failure.hint}</p> : null}
            </Alert>
          ) : null}
        </section>
      </Card>
    </div>
  );
}
