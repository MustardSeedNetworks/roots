// The shared first-run wizard. Order: Account, Updates (which claims the
// install, because setup/complete carries the update choice and the callout
// gate must never open before the operator chose), then, signed in, Secure
// your account, Host readiness and the product's own steps.
import { Alert } from '@mustardseednetworks/ui-shared/Alert';
import { Button } from '@mustardseednetworks/ui-shared/Button';
import { useCallback, useEffect, useState } from 'react';
import { type ApiError, toApiError } from '../errors.js';
import type { SetupStatus, UpdatesChoice } from '../firstrun.js';
import { type AccountErrors, AccountStep, type AccountValues } from './AccountStep.js';
import type { ProductStep, ReadinessCapability, SetupAdapter } from './adapter.js';
import { ReadinessStep } from './ReadinessStep.js';
import { offeredPasskey, SecureStep } from './SecureStep.js';
import { errorText, StepFrame } from './StepFrame.js';
import { UpdatesStep } from './UpdatesStep.js';
import { useLatest } from './useLatest.js';
import { useUnmountSignal } from './useUnmountSignal.js';

export interface SetupWizardProps {
  adapter: SetupAdapter;
  /**
   * The code from the first-run link: `takeSetupCode(window.location,
   * window.history)`, called once where the setup route is entered, never in
   * render (it clears the fragment, so a second call finds nothing).
   */
  code?: string | undefined;
}

type Step =
  | { kind: 'account'; title: string }
  | { kind: 'updates'; title: string }
  | { kind: 'secure'; title: string }
  | { kind: 'readiness'; title: string; readiness: ReadinessCapability }
  | { kind: 'product'; title: string; product: ProductStep };

type Status =
  | { kind: 'loading' }
  | { kind: 'failed'; error: ApiError }
  | { kind: 'pending'; status: SetupStatus };

const accountFields = new Set<string>(['code', 'username', 'password']);

export function SetupWizard({ adapter, code: linkCode }: SetupWizardProps) {
  const { copy, testIds: ids } = adapter;
  const unmountSignal = useUnmountSignal();
  const [status, setStatus] = useState<Status>({ kind: 'loading' });
  const [values, setValues] = useState<AccountValues>({
    code: linkCode ?? '',
    username: '',
    password: '',
  });
  // The claim password, kept for the Secure step's factor begin and dropped
  // once a factor is saved or the operator skips.
  const [factorPassword, setFactorPassword] = useState('');
  const [codeFromLink, setCodeFromLink] = useState(Boolean(linkCode));
  const [updates, setUpdates] = useState<UpdatesChoice>('on');
  const [fieldErrors, setFieldErrors] = useState<AccountErrors>({});
  const [claimError, setClaimError] = useState<ApiError | undefined>();
  const [claiming, setClaiming] = useState(false);
  const [current, setCurrent] = useState(0);
  const [moved, setMoved] = useState(false);

  const [retrying, setRetrying] = useState(false);
  const latest = useLatest(adapter);
  // Status is read once per mount and on Retry, never after the claim: the
  // claimed install answers needsSetup: false and would end the wizard.
  const loadStatus = useCallback(
    (signal: AbortSignal) => {
      latest.current.status(signal).then(
        (result) => {
          if (signal.aborted) return;
          setRetrying(false);
          if (!result.needsSetup) {
            latest.current.onAlreadySetUp();
            return;
          }
          setStatus({ kind: 'pending', status: result });
          setValues((v) =>
            v.username === '' ? { ...v, username: result.defaultUsername ?? '' } : v,
          );
          setUpdates(result.defaultUpdates ?? 'on');
        },
        (err: unknown) => {
          if (signal.aborted) return;
          setRetrying(false);
          setStatus({ kind: 'failed', error: toApiError(err) });
        },
      );
    },
    [latest],
  );
  useEffect(() => {
    const controller = new AbortController();
    loadStatus(controller.signal);
    return () => controller.abort();
  }, [loadStatus]);
  // A refused code may have expired, and the server may have issued a fresh
  // one: re-read only the code's status so "works until" is not stale. The
  // operator's choices stay, and a failed re-read keeps the screen as it is.
  const refreshCode = (signal: AbortSignal) => {
    latest.current.status(signal).then(
      (result) => {
        if (signal.aborted) return;
        if (!result.needsSetup) {
          latest.current.onAlreadySetUp();
          return;
        }
        setStatus({ kind: 'pending', status: result });
      },
      () => undefined,
    );
  };
  const retry = () => {
    // The failure stays on screen, Retry keeps focus, and a recovered status
    // moves focus to the first step's heading.
    setRetrying(true);
    setMoved(true);
    loadStatus(unmountSignal());
  };

  const passkey = offeredPasskey(adapter.passkey);
  const secures = Boolean(adapter.totp || passkey);
  const steps: Step[] = [
    { kind: 'account', title: copy.account.title },
    { kind: 'updates', title: copy.updates.title },
    ...(secures ? [{ kind: 'secure' as const, title: copy.secure.title }] : []),
    ...(adapter.readiness
      ? [{ kind: 'readiness' as const, title: copy.readiness.title, readiness: adapter.readiness }]
      : []),
    ...(adapter.productSteps ?? []).map((product) => ({
      kind: 'product' as const,
      title: product.title,
      product,
    })),
  ];

  const goTo = (index: number) => {
    setMoved(true);
    setCurrent(index);
  };
  const next = () => {
    if (current + 1 < steps.length) goTo(current + 1);
    else adapter.onComplete('signed-in');
  };

  const claim = async () => {
    setClaiming(true);
    setClaimError(undefined);
    setFieldErrors({});
    try {
      const outcome = await adapter.complete(
        { code: values.code.trim(), username: values.username, password: values.password, updates },
        unmountSignal(),
      );
      // The password leaves the form with the claim; only the Secure step
      // keeps it, for its factor begin.
      if (outcome === 'signed-in' && secures) setFactorPassword(values.password);
      setValues((v) => ({ ...v, password: '' }));
      if (outcome === 'claimed' || steps.length === 2) adapter.onComplete(outcome);
      else goTo(2);
    } catch (err) {
      const error = toApiError(err);
      if (error.field !== undefined && accountFields.has(error.field)) {
        if (error.field === 'code') {
          setCodeFromLink(false);
          refreshCode(unmountSignal());
        }
        setFieldErrors({ [error.field]: errorText(error, copy) });
        goTo(0);
      } else {
        setClaimError(error);
      }
    } finally {
      setClaiming(false);
    }
  };

  if (status.kind === 'loading') {
    return (
      <div data-testid={ids.wizard}>
        <p role="status" data-testid={ids.loading} className="text-sm text-text-muted">
          {copy.loading}
        </p>
      </div>
    );
  }

  if (status.kind === 'failed') {
    return (
      <div data-testid={ids.wizard}>
        <Alert tone="error" title={copy.statusErrorTitle} data-testid={ids.statusError}>
          <p>{errorText(status.error, copy)}</p>
          {status.error.hint ? <p>{status.error.hint}</p> : null}
          {retrying ? (
            <p role="status" data-testid={ids.loading}>
              {copy.loading}
            </p>
          ) : null}
          <Button size="sm" className="mt-2" onClick={retry} data-testid={ids.retry}>
            {copy.retry}
          </Button>
        </Alert>
      </div>
    );
  }

  const { status: setup } = status;
  const body = (step: Step) => {
    switch (step.kind) {
      case 'account':
        return (
          <AccountStep
            values={values}
            onChange={setValues}
            codeFromLink={codeFromLink}
            codeStep={setup.setupCodeStep}
            expiresAt={setup.expiresAt}
            errors={fieldErrors}
            onContinue={() => goTo(1)}
            copy={copy}
            ids={ids}
          />
        );
      case 'updates':
        return (
          <UpdatesStep
            value={updates}
            onChange={setUpdates}
            busy={claiming}
            error={claimError ? errorText(claimError, copy) : undefined}
            hint={claimError?.hint}
            onBack={() => goTo(0)}
            onSubmit={() => void claim()}
            copy={copy}
            ids={ids}
          />
        );
      case 'secure':
        return (
          <SecureStep
            totp={adapter.totp}
            passkey={passkey}
            passkeyUnsupported={adapter.passkey !== undefined && passkey === undefined}
            password={factorPassword}
            forgetPassword={() => setFactorPassword('')}
            onNext={next}
            copy={copy}
            ids={ids}
          />
        );
      case 'readiness':
        return <ReadinessStep readiness={step.readiness} onNext={next} copy={copy} ids={ids} />;
      case 'product':
        return <div data-testid={ids.productStep}>{step.product.render(next)}</div>;
    }
  };

  return (
    <div data-testid={ids.wizard} className="flex flex-col gap-6">
      <ol aria-label={copy.progress} data-testid={ids.progress} className="flex flex-wrap gap-2">
        {steps.map((s, i) => (
          <li
            key={s.kind === 'product' ? `product-${s.product.id}` : s.kind}
            aria-current={i === current ? 'step' : undefined}
            className={
              i === current
                ? 'rounded-full bg-brand-primary px-3 py-1 text-xs font-medium text-on-brand'
                : 'rounded-full bg-surface-sunken px-3 py-1 text-xs text-text-muted'
            }
          >
            {s.title}
          </li>
        ))}
      </ol>
      {steps.map((step, i) =>
        i === current ? (
          <StepFrame
            key={step.kind === 'product' ? `product-${step.product.id}` : step.kind}
            title={step.title}
            position={copy.stepOf(i + 1, steps.length)}
            focusHeading={moved}
            headingTestId={ids.stepHeading}
          >
            {body(step)}
          </StepFrame>
        ) : null,
      )}
    </div>
  );
}
