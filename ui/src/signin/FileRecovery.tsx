// File-trigger recovery (roots pkg/recovery): an administrator on the host
// creates the trigger file, reads the token it produces, and sets a new
// password with it. The page polls the status until a token is outstanding,
// so the operator never has to reload it.
import { Alert } from '@mustardseednetworks/ui-shared/Alert';
import { Button } from '@mustardseednetworks/ui-shared/Button';
import { Card } from '@mustardseednetworks/ui-shared/Card';
import { FormField } from '@mustardseednetworks/ui-shared/FormField';
import { Input } from '@mustardseednetworks/ui-shared/Input';
import { type FormEvent, useEffect, useRef, useState } from 'react';
import { toApiError } from '../errors.js';
import type { RecoveryStatus } from '../firstrun.js';
import { HostStepCommand } from '../HostStepCommand.js';
import { useUnmountSignal } from '../setup/useUnmountSignal.js';
import type { FileRecoveryProps } from './adapter.js';

/** How often the status is read while no token is outstanding. */
export const RECOVERY_POLL_MS = 3000;

type Field = 'token' | 'password';

export function FileRecovery({ adapter, onSignIn, onUsePasskey }: FileRecoveryProps) {
  const { copy, testIds: ids } = adapter;
  const unmountSignal = useUnmountSignal();
  const [status, setStatus] = useState<RecoveryStatus | undefined>();
  const [statusFailed, setStatusFailed] = useState(false);
  const [done, setDone] = useState(false);
  const [token, setToken] = useState('');
  const [password, setPassword] = useState('');
  const [errors, setErrors] = useState<Partial<Record<Field, string | undefined>>>({});
  const [failure, setFailure] = useState<string | undefined>();
  const [busy, setBusy] = useState(false);
  const heading = useRef<HTMLHeadingElement>(null);
  const active = status?.active === true;

  // Read the status now, then keep reading it until a token is outstanding.
  useEffect(() => {
    if (done || active) return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    const read = async () => {
      try {
        setStatus(await adapter.status(controller.signal));
        setStatusFailed(false);
      } catch (err) {
        if (toApiError(err).code === 'aborted') return;
        setStatusFailed(true);
      }
      if (!controller.signal.aborted) timer = setTimeout(() => void read(), RECOVERY_POLL_MS);
    };
    void read();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [adapter, active, done]);

  useEffect(() => {
    if (done) heading.current?.focus();
  }, [done]);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    const empty: Partial<Record<Field, string | undefined>> = {};
    if (token.trim() === '') empty.token = copy.required;
    if (password === '') empty.password = copy.required;
    setErrors(empty);
    if (Object.keys(empty).length > 0) return;
    setBusy(true);
    setFailure(undefined);
    try {
      await adapter.complete({ token: token.trim(), password }, unmountSignal());
      setToken('');
      setPassword('');
      setDone(true);
    } catch (err) {
      const error = toApiError(err);
      if (error.code === 'aborted') return;
      if (error.field === 'token') setErrors({ token: copy.tokenInvalid });
      else if (error.field === 'password') setErrors({ password: error.message });
      else if (error.code === 'rate_limited') setFailure(copy.rateLimited(error.retryAfter));
      else setFailure(error.message);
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
          {done ? (
            <>
              <Alert tone="success" data-testid={ids.done}>
                {copy.done}
              </Alert>
              <div>
                <Button variant="primary" onClick={onSignIn} data-testid={ids.signIn}>
                  {copy.signIn}
                </Button>
              </div>
            </>
          ) : (
            <>
              <p className="text-sm text-text-secondary">{copy.intro}</p>
              {status?.triggerStep && !active ? (
                <HostStepCommand
                  step={status.triggerStep}
                  where={copy.triggerStep}
                  copyLabel={copy.copy}
                  copiedLabel={copy.copied}
                  testId={ids.triggerStep}
                  copyTestId={ids.triggerCopy}
                />
              ) : null}
              {active && status?.tokenStep ? (
                <HostStepCommand
                  step={status.tokenStep}
                  where={copy.tokenStep}
                  copyLabel={copy.copy}
                  copiedLabel={copy.copied}
                  testId={ids.tokenStep}
                  copyTestId={ids.tokenCopy}
                />
              ) : null}
              {active && status?.expiresAt ? (
                <p className="text-xs text-text-muted" data-testid={ids.expires}>
                  {copy.expires(new Date(status.expiresAt))}
                </p>
              ) : null}
              {statusFailed ? (
                <Alert tone="warning" data-testid={ids.statusError}>
                  {copy.statusFailed}
                </Alert>
              ) : null}
              <form noValidate onSubmit={(e) => void submit(e)} className="flex flex-col gap-4">
                <FormField label={copy.token} required error={errors.token}>
                  {(control) => (
                    <Input
                      {...control}
                      data-testid={ids.tokenInput}
                      autoComplete="one-time-code"
                      spellCheck={false}
                      disabled={!active}
                      value={token}
                      onChange={(e) => {
                        setErrors((m) => ({ ...m, token: undefined }));
                        setToken(e.target.value);
                      }}
                    />
                  )}
                </FormField>
                <FormField
                  label={copy.password}
                  required
                  hint={copy.passwordHint}
                  error={errors.password}
                >
                  {(control) => (
                    <Input
                      {...control}
                      type="password"
                      data-testid={ids.passwordInput}
                      autoComplete="new-password"
                      disabled={!active}
                      value={password}
                      onChange={(e) => {
                        setErrors((m) => ({ ...m, password: undefined }));
                        setPassword(e.target.value);
                      }}
                    />
                  )}
                </FormField>
                <div className="flex flex-wrap gap-3">
                  <Button
                    type="submit"
                    variant="primary"
                    loading={busy}
                    disabled={!active}
                    data-testid={ids.submit}
                  >
                    {copy.submit}
                  </Button>
                  {onUsePasskey ? (
                    <Button
                      variant="secondary"
                      disabled={busy}
                      onClick={onUsePasskey}
                      data-testid={ids.usePasskey}
                    >
                      {copy.usePasskey}
                    </Button>
                  ) : null}
                  <Button
                    variant="ghost"
                    disabled={busy}
                    onClick={onSignIn}
                    data-testid={ids.cancel}
                  >
                    {copy.cancel}
                  </Button>
                </div>
              </form>
              {failure !== undefined ? (
                <Alert tone="error" data-testid={ids.error}>
                  {failure}
                </Alert>
              ) : null}
            </>
          )}
        </section>
      </Card>
    </div>
  );
}
