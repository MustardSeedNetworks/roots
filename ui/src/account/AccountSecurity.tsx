// The signed-in operator's account security. One change is open at a time; a
// change is reported as saved only after the server accepted it, and the
// lists are re-read from the server rather than edited in place.
import { Alert } from '@mustardseednetworks/ui-shared/Alert';
import { Button } from '@mustardseednetworks/ui-shared/Button';
import { Card } from '@mustardseednetworks/ui-shared/Card';
import { Checkbox } from '@mustardseednetworks/ui-shared/Checkbox';
import { FormField } from '@mustardseednetworks/ui-shared/FormField';
import { Input } from '@mustardseednetworks/ui-shared/Input';
import { type FormEvent, type ReactNode, useCallback, useEffect, useState } from 'react';
import { type ApiError, toApiError } from '../errors.js';
import type { TotpEnrolment } from '../setup/adapter.js';
import { useUnmountSignal } from '../setup/useUnmountSignal.js';
import { isStepUpPasswordWrong } from '../stepup.js';
import { createPasskeyCredential, isWrongPasskeyHost, supportsPasskeys } from '../webauthn.js';
import type { AccountSecurityProps, PasskeyEntry } from './adapter.js';

type Action =
  | { kind: 'password' }
  | { kind: 'passkey-add' }
  | { kind: 'passkey-rename'; entry: PasskeyEntry }
  | { kind: 'passkey-remove'; entry: PasskeyEntry }
  | { kind: 'totp-begin' }
  | { kind: 'totp-confirm'; enrolment: TotpEnrolment }
  | { kind: 'totp-remove' };

type Field = 'current' | 'next' | 'name' | 'code';
type Errors = Partial<Record<Field, string | undefined>>;

export function AccountSecurity({ adapter, onSignedOut, embedded = false }: AccountSecurityProps) {
  const { copy, testIds: ids, passkeys, totp, apiTokens } = adapter;
  const unmountSignal = useUnmountSignal();
  const [action, setAction] = useState<Action | null>(null);
  const [current, setCurrent] = useState('');
  const [next, setNext] = useState('');
  const [name, setName] = useState('');
  const [code, setCode] = useState('');
  const [errors, setErrors] = useState<Errors>({});
  const [failure, setFailure] = useState<string | undefined>();
  const [success, setSuccess] = useState<string | undefined>();
  const [busy, setBusy] = useState(false);
  const [entries, setEntries] = useState<readonly PasskeyEntry[] | undefined>();
  const [totpOn, setTotpOn] = useState<boolean | undefined>();
  const [tokenCount, setTokenCount] = useState(0);
  const [revokeTokens, setRevokeTokens] = useState(false);

  const load = useCallback(
    (signal: AbortSignal) => {
      const fail = (err: unknown) => {
        const error = toApiError(err);
        if (error.code !== 'aborted') setFailure(error.message);
      };
      passkeys?.list(signal).then(setEntries, fail);
      totp?.enabled(signal).then(setTotpOn, fail);
    },
    [passkeys, totp],
  );
  useEffect(() => {
    const controller = new AbortController();
    load(controller.signal);
    return () => controller.abort();
  }, [load]);

  const open = (next: Action | null) => {
    setAction(next);
    setCurrent('');
    setNext('');
    setCode('');
    setName(next?.kind === 'passkey-rename' ? next.entry.name : copy.passkeys.defaultName);
    setErrors({});
    setFailure(undefined);
    if (next !== null) setSuccess(undefined);
  };

  const openPassword = () => {
    open({ kind: 'password' });
    setTokenCount(0);
    setRevokeTokens(false);
    apiTokens?.count(unmountSignal()).then(setTokenCount, (err) => failWith(toApiError(err)));
  };

  const failWith = (error: ApiError) => {
    if (error.code === 'aborted') return;
    if (isStepUpPasswordWrong(error)) setErrors({ current: copy.passwordWrong });
    else if (error.field === 'newPassword') setErrors({ next: error.message });
    else if (error.field === 'code') setErrors({ code: copy.totp.codeWrong });
    else if (error.code === 'rate_limited') setFailure(copy.rateLimited(error.retryAfter));
    else setFailure(error.message);
  };

  /** Validates the named fields, runs the change, and reports it saved only once it resolved. */
  const submit =
    (required: Partial<Record<Field, string>>, work: () => Promise<string | undefined>) =>
    async (event: FormEvent) => {
      event.preventDefault();
      const empty: Errors = {};
      for (const [field, value] of Object.entries(required) as [Field, string][]) {
        if (value.trim() === '') empty[field] = copy.required;
      }
      setErrors(empty);
      if (Object.keys(empty).length > 0) return;
      setBusy(true);
      setFailure(undefined);
      try {
        const saved = await work();
        if (saved !== undefined) {
          open(null);
          setSuccess(saved);
          load(unmountSignal());
        }
      } catch (err) {
        if (err instanceof DOMException && err.name === 'NotAllowedError') {
          setFailure(copy.passkeys.cancelled);
        } else if (isWrongPasskeyHost(err)) {
          setFailure(copy.passkeys.needsHostName);
        } else {
          failWith(toApiError(err));
        }
      } finally {
        setBusy(false);
      }
    };

  const signOut = async () => {
    setBusy(true);
    setFailure(undefined);
    try {
      await adapter.signOut(unmountSignal());
      onSignedOut();
    } catch (err) {
      failWith(toApiError(err));
    } finally {
      setBusy(false);
    }
  };

  const currentField = (
    <FormField label={copy.currentPassword} required error={errors.current}>
      {(control) => (
        <Input
          {...control}
          type="password"
          autoComplete="current-password"
          data-testid={ids.currentPasswordInput}
          value={current}
          onChange={(e) => {
            setErrors((m) => ({ ...m, current: undefined }));
            setCurrent(e.target.value);
          }}
        />
      )}
    </FormField>
  );
  const codeField = (
    <FormField label={copy.totp.code} required error={errors.code}>
      {(control) => (
        <Input
          {...control}
          inputMode="numeric"
          autoComplete="one-time-code"
          data-testid={ids.totpCodeInput}
          value={code}
          onChange={(e) => {
            setErrors((m) => ({ ...m, code: undefined }));
            setCode(e.target.value);
          }}
        />
      )}
    </FormField>
  );
  const nameField = (
    <FormField label={copy.passkeys.name} required error={errors.name}>
      {(control) => (
        <Input
          {...control}
          data-testid={ids.passkeyNameInput}
          value={name}
          onChange={(e) => {
            setErrors((m) => ({ ...m, name: undefined }));
            setName(e.target.value);
          }}
        />
      )}
    </FormField>
  );
  const actions = (save: string) => (
    <div className="flex flex-wrap gap-3">
      <Button type="submit" variant="primary" loading={busy} data-testid={ids.confirm}>
        {save}
      </Button>
      <Button variant="link" disabled={busy} onClick={() => open(null)} data-testid={ids.cancel}>
        {copy.cancel}
      </Button>
    </div>
  );
  const form = (
    onSubmit: (event: FormEvent) => Promise<void>,
    save: string,
    children: ReactNode,
  ) => (
    <form noValidate onSubmit={(e) => void onSubmit(e)} className="flex flex-col gap-4">
      {children}
      {actions(save)}
    </form>
  );

  const panel = (): ReactNode => {
    switch (action?.kind) {
      case undefined:
        return null;
      case 'password':
        return form(
          submit({ current, next }, async () => {
            await adapter.changePassword(
              {
                currentPassword: current,
                newPassword: next,
                ...(revokeTokens && { revokeApiTokens: true as const }),
              },
              unmountSignal(),
            );
            return copy.password.saved;
          }),
          copy.password.save,
          <>
            {currentField}
            <FormField
              label={copy.password.newPassword}
              required
              hint={copy.password.hint}
              error={errors.next}
            >
              {(control) => (
                <Input
                  {...control}
                  type="password"
                  autoComplete="new-password"
                  data-testid={ids.newPasswordInput}
                  value={next}
                  onChange={(e) => {
                    setErrors((m) => ({ ...m, next: undefined }));
                    setNext(e.target.value);
                  }}
                />
              )}
            </FormField>
            {apiTokens && tokenCount > 0 && (
              <Checkbox
                checked={revokeTokens}
                onChange={setRevokeTokens}
                label={apiTokens.revokeAll}
                description={apiTokens.staying(tokenCount)}
                data-testid={apiTokens.testId}
              />
            )}
          </>,
        );
      case 'passkey-add':
        return passkeys
          ? form(
              submit({ current, name }, async () => {
                const options = await passkeys.begin(current, unmountSignal());
                const credential = await createPasskeyCredential(options, unmountSignal());
                await passkeys.finish(credential, name.trim(), unmountSignal());
                return copy.passkeys.added;
              }),
              copy.passkeys.save,
              <>
                {nameField}
                {currentField}
              </>,
            )
          : null;
      case 'passkey-rename':
        return passkeys
          ? form(
              submit({ name }, async () => {
                await passkeys.rename(action.entry.id, name.trim(), unmountSignal());
                return copy.passkeys.renamed;
              }),
              copy.passkeys.save,
              nameField,
            )
          : null;
      case 'passkey-remove':
        return passkeys
          ? form(
              submit({ current }, async () => {
                await passkeys.remove(action.entry.id, current, unmountSignal());
                return copy.passkeys.removed;
              }),
              copy.passkeys.remove,
              <>
                <p className="text-sm text-text-secondary">
                  {copy.passkeys.removeConfirm(action.entry.name)}
                </p>
                {currentField}
              </>,
            )
          : null;
      case 'totp-begin':
        return totp
          ? form(
              submit({ current }, async () => {
                const enrolment = await totp.begin(current, unmountSignal());
                open({ kind: 'totp-confirm', enrolment });
                return undefined;
              }),
              copy.totp.setUp,
              currentField,
            )
          : null;
      case 'totp-confirm':
        return totp
          ? form(
              submit({ code }, async () => {
                await totp.confirm(code.trim(), unmountSignal());
                return copy.totp.enabled;
              }),
              copy.totp.verify,
              <>
                {totp.renderQr?.(action.enrolment.uri)}
                <div className="flex flex-col gap-1">
                  <p className="text-sm text-text-secondary">{copy.totp.secret}</p>
                  <code
                    data-testid={ids.totpSecret}
                    className="break-all rounded-lg bg-surface-sunken p-2 text-sm text-text-primary"
                  >
                    {action.enrolment.secret}
                  </code>
                </div>
                {codeField}
              </>,
            )
          : null;
      case 'totp-remove':
        return totp
          ? form(
              submit({ current, code }, async () => {
                await totp.remove({ password: current, code: code.trim() }, unmountSignal());
                return copy.totp.removed;
              }),
              copy.totp.remove,
              <>
                {currentField}
                {codeField}
              </>,
            )
          : null;
    }
  };

  const idle = action === null;
  const content = (
    <>
      {success !== undefined ? (
        <Alert tone="success" data-testid={ids.success}>
          {success}
        </Alert>
      ) : null}
      {failure !== undefined ? (
        <Alert tone="error" data-testid={ids.error}>
          {failure}
        </Alert>
      ) : null}
      {panel()}
      <section className="flex flex-col gap-2">
        <h3 className="font-medium text-text-primary">{copy.password.heading}</h3>
        <div>
          <Button
            variant="secondary"
            disabled={!idle}
            onClick={openPassword}
            data-testid={ids.passwordChange}
          >
            {copy.password.change}
          </Button>
        </div>
      </section>
      {passkeys ? (
        <section className="flex flex-col gap-2">
          <h3 className="font-medium text-text-primary">{copy.passkeys.heading}</h3>
          <p className="text-sm text-text-secondary">
            {supportsPasskeys() ? copy.passkeys.intro : copy.passkeys.unsupported}
          </p>
          <ul data-testid={ids.passkeysList} className="flex flex-col gap-2">
            {entries?.length === 0 ? (
              <li className="text-sm text-text-muted">{copy.passkeys.none}</li>
            ) : null}
            {entries?.map((entry) => (
              <li
                key={entry.id}
                data-testid={`${ids.passkeyRow}-${entry.id}`}
                className="flex flex-wrap items-center gap-3"
              >
                <span className="font-medium text-text-primary">{entry.name}</span>
                <span className="text-xs text-text-muted">
                  {copy.passkeys.created(new Date(entry.createdAt))}
                  {entry.lastUsedAt
                    ? ` · ${copy.passkeys.lastUsed(new Date(entry.lastUsedAt))}`
                    : ''}
                </span>
                <Button
                  variant="link"
                  size="sm"
                  disabled={!idle}
                  aria-label={`${copy.passkeys.rename}: ${entry.name}`}
                  onClick={() => open({ kind: 'passkey-rename', entry })}
                  data-testid={`${ids.passkeyRow}-${entry.id}-rename`}
                >
                  {copy.passkeys.rename}
                </Button>
                <Button
                  variant="link"
                  size="sm"
                  disabled={!idle}
                  aria-label={`${copy.passkeys.remove}: ${entry.name}`}
                  onClick={() => open({ kind: 'passkey-remove', entry })}
                  data-testid={`${ids.passkeyRow}-${entry.id}-remove`}
                >
                  {copy.passkeys.remove}
                </Button>
              </li>
            ))}
          </ul>
          {supportsPasskeys() ? (
            <div>
              <Button
                variant="secondary"
                disabled={!idle}
                onClick={() => open({ kind: 'passkey-add' })}
                data-testid={ids.passkeyAdd}
              >
                {copy.passkeys.add}
              </Button>
            </div>
          ) : null}
        </section>
      ) : null}
      {totp ? (
        <section className="flex flex-col gap-2">
          <h3 className="font-medium text-text-primary">{copy.totp.heading}</h3>
          {totpOn !== undefined ? (
            <p className="text-sm text-text-secondary" data-testid={ids.totpStatus}>
              {totpOn ? copy.totp.on : copy.totp.off}
            </p>
          ) : null}
          <div>
            {totpOn === false ? (
              <Button
                variant="secondary"
                disabled={!idle}
                onClick={() => open({ kind: 'totp-begin' })}
                data-testid={ids.totpSetUp}
              >
                {copy.totp.setUp}
              </Button>
            ) : null}
            {totpOn === true ? (
              <Button
                variant="secondary"
                disabled={!idle}
                onClick={() => open({ kind: 'totp-remove' })}
                data-testid={ids.totpRemove}
              >
                {copy.totp.remove}
              </Button>
            ) : null}
          </div>
        </section>
      ) : null}
      <section className="flex flex-col gap-2">
        <h3 className="font-medium text-text-primary">{copy.signOut.heading}</h3>
        <div>
          <Button
            variant="secondary"
            loading={busy && idle}
            disabled={!idle}
            onClick={() => void signOut()}
            data-testid={ids.signOut}
          >
            {copy.signOut.button}
          </Button>
        </div>
      </section>
    </>
  );
  if (embedded) {
    return (
      <div data-testid={ids.page} className="flex flex-col gap-6">
        {content}
      </div>
    );
  }
  return (
    <div data-testid={ids.page}>
      <Card padding="lg">
        <section aria-labelledby={`${ids.heading}-title`} className="flex flex-col gap-6">
          <h2
            id={`${ids.heading}-title`}
            data-testid={ids.heading}
            className="text-lg font-semibold text-text-primary"
          >
            {copy.title}
          </h2>
          {content}
        </section>
      </Card>
    </div>
  );
}
