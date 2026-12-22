import { Alert } from '@mustardseednetworks/ui-shared/Alert';
import { Button } from '@mustardseednetworks/ui-shared/Button';
import { FormField } from '@mustardseednetworks/ui-shared/FormField';
import { Input } from '@mustardseednetworks/ui-shared/Input';
import { type FormEvent, useState } from 'react';
import { type ApiError, toApiError } from '../errors.js';
import { createPasskeyCredential, isWrongPasskeyHost, supportsPasskeys } from '../webauthn.js';
import type {
  PasskeyCapability,
  SetupCopy,
  SetupTestIds,
  TotpCapability,
  TotpEnrolment,
} from './adapter.js';
import { errorText } from './StepFrame.js';
import { useUnmountSignal } from './useUnmountSignal.js';

interface SecureStepProps {
  totp: TotpCapability | undefined;
  /** Omitted, too, when the browser cannot create passkeys. */
  passkey: PasskeyCapability | undefined;
  /** The product offers passkeys but this browser cannot create one. */
  passkeyUnsupported: boolean;
  /** The claim password, for the factor's begin to trade for a step-up grant. */
  password: string;
  /** Drops the password: a factor was saved or the operator skipped. */
  forgetPassword(): void;
  onNext(): void;
  copy: SetupCopy;
  ids: SetupTestIds;
}

type Failure = { message: string; hint?: string };

type Phase =
  | { kind: 'choose' }
  | { kind: 'totp'; enrolment: TotpEnrolment }
  | { kind: 'done'; message: string; passkey: boolean };

/** The passkey the step offers: the product's capability, when this browser can use it. */
export function offeredPasskey(passkey: PasskeyCapability | undefined) {
  return passkey && supportsPasskeys() ? passkey : undefined;
}

export function SecureStep({
  totp,
  passkey,
  passkeyUnsupported,
  password,
  forgetPassword,
  onNext,
  copy,
  ids,
}: SecureStepProps) {
  const text = copy.secure;
  const unmountSignal = useUnmountSignal();
  const [phase, setPhase] = useState<Phase>({ kind: 'choose' });
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Failure | undefined>();
  const [code, setCode] = useState('');

  const fail = (error: ApiError) => {
    const message = errorText(error, copy);
    setFailure(error.hint === undefined ? { message } : { message, hint: error.hint });
  };

  // A failed begin, a wrong code or a cancelled ceremony keeps the password,
  // so the retry can begin again.
  const finish = (message: string, passkey: boolean) => {
    forgetPassword();
    setPhase({ kind: 'done', message, passkey });
  };

  const skip = () => {
    forgetPassword();
    onNext();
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

  const startTotp = (capability: TotpCapability) =>
    run(async () => {
      try {
        setPhase({ kind: 'totp', enrolment: await capability.begin(password, unmountSignal()) });
      } catch (err) {
        fail(toApiError(err));
      }
    });

  const confirmTotp = (capability: TotpCapability) => (event: FormEvent) => {
    event.preventDefault();
    void run(async () => {
      try {
        await capability.confirm(code.trim(), unmountSignal());
        finish(text.totpDone, false);
      } catch (err) {
        fail(toApiError(err));
      }
    });
  };

  const addPasskey = (capability: PasskeyCapability) =>
    run(async () => {
      try {
        const options = await capability.begin(password, unmountSignal());
        const credential = await createPasskeyCredential(options, unmountSignal());
        await capability.finish(credential, unmountSignal());
        finish(text.passkeyDone, true);
      } catch (err) {
        // A cancelled and a timed-out ceremony both arrive as NotAllowedError;
        // the copy covers both rather than guessing which.
        if (err instanceof DOMException && err.name === 'NotAllowedError') {
          setFailure({ message: text.passkeyCancelled });
        } else if (isWrongPasskeyHost(err)) {
          setFailure({ message: text.passkeyNeedsHostName });
        } else if (err instanceof DOMException && err.name === 'NotSupportedError') {
          setFailure({ message: text.passkeyUnsupported });
        } else {
          fail(toApiError(err));
        }
      }
    });

  return (
    <div className="flex flex-col gap-4">
      <p className="text-sm text-text-secondary">{text.intro}</p>
      {phase.kind === 'choose' ? (
        <>
          {passkeyUnsupported ? (
            <p className="text-xs text-text-muted">{text.passkeyUnsupported}</p>
          ) : null}
          <div className="flex flex-wrap gap-3">
            {totp ? (
              <Button
                variant="primary"
                loading={busy}
                onClick={() => void startTotp(totp)}
                data-testid={ids.totpStart}
              >
                {text.totp}
              </Button>
            ) : null}
            {passkey ? (
              <Button
                variant={totp ? 'secondary' : 'primary'}
                loading={busy}
                onClick={() => void addPasskey(passkey)}
                data-testid={ids.passkeyStart}
              >
                {text.passkey}
              </Button>
            ) : null}
            <Button variant="ghost" disabled={busy} onClick={skip} data-testid={ids.secureSkip}>
              {text.skip}
            </Button>
          </div>
        </>
      ) : null}
      {phase.kind === 'totp' && totp ? (
        <form noValidate onSubmit={confirmTotp(totp)} className="flex flex-col gap-4">
          {totp.renderQr?.(phase.enrolment.uri)}
          <div className="flex flex-col gap-1">
            <p className="text-sm text-text-secondary">{text.totpSecret}</p>
            <code
              data-testid={ids.totpSecret}
              className="break-all rounded-lg bg-surface-sunken p-2 text-sm text-text-primary"
            >
              {phase.enrolment.secret}
            </code>
          </div>
          <FormField label={text.totpCode} required>
            {(control) => (
              <Input
                {...control}
                data-testid={ids.totpCodeInput}
                inputMode="numeric"
                autoComplete="one-time-code"
                value={code}
                onChange={(e) => setCode(e.target.value)}
              />
            )}
          </FormField>
          <div className="flex gap-3">
            <Button
              type="submit"
              variant="primary"
              loading={busy}
              disabled={code.trim() === ''}
              data-testid={ids.totpConfirm}
            >
              {text.totpConfirm}
            </Button>
            <Button variant="ghost" disabled={busy} onClick={skip} data-testid={ids.secureSkip}>
              {text.skip}
            </Button>
          </div>
        </form>
      ) : null}
      {phase.kind === 'done' ? (
        <>
          <Alert tone="success">
            <p>{phase.message}</p>
            {phase.passkey ? <p>{text.passkeyRecovers}</p> : null}
          </Alert>
          <div>
            <Button variant="primary" onClick={onNext} data-testid={ids.secureContinue}>
              {copy.continue}
            </Button>
          </div>
        </>
      ) : null}
      {failure ? (
        <Alert tone="error" data-testid={ids.stepError}>
          <p>{failure.message}</p>
          {failure.hint ? <p>{failure.hint}</p> : null}
        </Alert>
      ) : null}
    </div>
  );
}
