import { Alert } from '@mustardseednetworks/ui-shared/Alert';
import { Button } from '@mustardseednetworks/ui-shared/Button';
import { FormField } from '@mustardseednetworks/ui-shared/FormField';
import { Input } from '@mustardseednetworks/ui-shared/Input';
import { StatusIndicator, type StatusTone } from '@mustardseednetworks/ui-shared/StatusPill';
import { type FormEvent, useCallback, useEffect, useRef, useState } from 'react';
import { type ApiError, toApiError } from '../errors.js';
import {
  type ApproveTarget,
  approveTarget,
  type ReadinessItem,
  type ReadinessReport,
  type ReadinessState,
} from '../readiness.js';
import { isStepUpPasswordWrong } from '../stepup.js';
import type { ReadinessCapability, SetupCopy, SetupTestIds } from './adapter.js';
import { errorText } from './StepFrame.js';
import { useLatest } from './useLatest.js';
import { useUnmountSignal } from './useUnmountSignal.js';

const tones: Record<ReadinessState, StatusTone> = {
  ready: 'success',
  missing: 'error',
  approve: 'warning',
  consent: 'warning',
};

interface ReadinessStepProps {
  readiness: ReadinessCapability;
  onNext(): void;
  copy: SetupCopy;
  ids: SetupTestIds;
}

interface Load {
  /** A request is in flight; whatever was shown stays, so focus is not lost. */
  loading: boolean;
  report: ReadinessReport | undefined;
  error: ApiError | undefined;
}

export function ReadinessStep({ readiness, onNext, copy, ids }: ReadinessStepProps) {
  const text = copy.readiness;
  const [load, setLoad] = useState<Load>({ loading: true, report: undefined, error: undefined });
  const latest = useLatest(readiness);
  const unmountSignal = useUnmountSignal();
  const loadReport = useCallback(
    (signal: AbortSignal) => {
      setLoad((l) => ({ ...l, loading: true }));
      latest.current.load(signal).then(
        (report) => {
          if (!signal.aborted) setLoad({ loading: false, report, error: undefined });
        },
        (err: unknown) => {
          if (!signal.aborted) setLoad((l) => ({ ...l, loading: false, error: toApiError(err) }));
        },
      );
    },
    [latest],
  );
  useEffect(() => {
    const controller = new AbortController();
    loadReport(controller.signal);
    return () => controller.abort();
  }, [loadReport]);
  const reload = () => loadReport(unmountSignal());
  const { report, error } = load;

  return (
    <div className="flex flex-col gap-4">
      <p className="text-sm text-text-secondary">{text.intro}</p>
      {load.loading ? (
        <p role="status" className="text-sm text-text-muted">
          {copy.loading}
        </p>
      ) : null}
      {error ? (
        <Alert tone="error" data-testid={ids.stepError}>
          <p>{errorText(error, copy)}</p>
          {error.hint ? <p>{error.hint}</p> : null}
          <Button size="sm" className="mt-2" onClick={reload} data-testid={ids.retry}>
            {copy.retry}
          </Button>
        </Alert>
      ) : null}
      {report ? (
        <>
          <ul className="flex flex-col gap-3" aria-busy={load.loading || undefined}>
            {report.items.map((item) => (
              <ReadinessRow
                key={item.id}
                item={item}
                readiness={readiness}
                onChanged={reload}
                copy={copy}
                ids={ids}
              />
            ))}
          </ul>
          <p className="text-sm text-text-secondary">
            {report.ready ? text.allReady : text.pending}
          </p>
        </>
      ) : null}
      <div>
        <Button variant="primary" onClick={onNext} data-testid={ids.readinessContinue}>
          {copy.continue}
        </Button>
      </div>
    </div>
  );
}

interface ReadinessRowProps {
  item: ReadinessItem;
  readiness: ReadinessCapability;
  /** The host changed (or may have): fetch the report again. */
  onChanged(): void;
  copy: SetupCopy;
  ids: SetupTestIds;
}

export function ReadinessRow({ item, readiness, onChanged, copy, ids }: ReadinessRowProps) {
  const text = copy.readiness;
  const { action } = item;
  const target = approveTarget(action);
  const row = useRef<HTMLLIElement>(null);
  // The control that was pressed may vanish with the new state (an approved
  // item has no form), so the row keeps focus across the reload.
  const changed = () => {
    row.current?.focus();
    onChanged();
  };
  return (
    <li
      ref={row}
      tabIndex={-1}
      data-testid={ids.readinessItem}
      data-item-id={item.id}
      data-state={item.state}
      className="flex items-start gap-3 rounded-lg border border-hairline p-3 focus:outline-none focus-visible:outline focus-visible:outline-2 focus-visible:outline-brand-primary"
    >
      <StatusIndicator tone={tones[item.state]} label={text.state[item.state]} />
      <div className="flex min-w-0 flex-1 flex-col gap-2">
        <p className="text-sm font-medium text-text-primary">
          {item.title}
          <span className="ml-2 text-xs font-normal text-text-muted">{text.state[item.state]}</span>
        </p>
        {item.detail ? <p className="text-sm text-text-secondary">{item.detail}</p> : null}
        {item.state === 'missing' && action?.installer ? (
          <p className="text-sm text-text-secondary">
            <span className="font-medium">{text.installer}</span> {action.installer}
          </p>
        ) : null}
        {item.state === 'approve' && target ? (
          <ApproveForm
            target={target}
            title={item.title}
            readiness={readiness}
            onApproved={changed}
            copy={copy}
            ids={ids}
          />
        ) : null}
        {item.state === 'consent' && action?.steps ? (
          <>
            {action.os ? (
              <p className="text-xs text-text-muted">{text.consentOn(action.os)}</p>
            ) : null}
            <ol className="ml-5 list-decimal text-sm text-text-secondary">
              {action.steps.map((step) => (
                <li key={step}>{step}</li>
              ))}
            </ol>
            <div className="flex flex-wrap gap-3">
              {action.deepLink ? (
                <a
                  href={action.deepLink}
                  className="text-sm font-medium text-brand-primary underline"
                >
                  {text.openSettings}
                </a>
              ) : null}
              <Button size="sm" onClick={changed} data-testid={ids.readinessRecheck}>
                {text.recheck}
              </Button>
            </div>
          </>
        ) : null}
      </div>
    </li>
  );
}

interface ApproveFormProps {
  target: ApproveTarget;
  title: string;
  readiness: ReadinessCapability;
  onApproved(): void;
  copy: SetupCopy;
  ids: SetupTestIds;
}

function ApproveForm({ target, title, readiness, onApproved, copy, ids }: ApproveFormProps) {
  const text = copy.readiness;
  const unmountSignal = useUnmountSignal();
  const [open, setOpen] = useState(false);
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [passwordError, setPasswordError] = useState<string | undefined>();
  const [failure, setFailure] = useState<ApiError | undefined>();

  if (!open) {
    return (
      <div>
        <Button
          size="sm"
          variant="primary"
          aria-label={`${text.approve}: ${title}`}
          onClick={() => setOpen(true)}
          data-testid={ids.readinessApprove}
        >
          {text.approve}
        </Button>
      </div>
    );
  }

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setPasswordError(undefined);
    setFailure(undefined);
    try {
      await readiness.approve(target, password, unmountSignal());
      onApproved();
    } catch (err) {
      const error = toApiError(err);
      if (isStepUpPasswordWrong(error)) setPasswordError(error.message);
      else setFailure(error);
      setBusy(false);
    } finally {
      setPassword('');
    }
  };

  return (
    <form noValidate onSubmit={(e) => void submit(e)} className="flex flex-col gap-3">
      <FormField label={text.approvePassword} required error={passwordError}>
        {(control) => (
          <Input
            {...control}
            type="password"
            autoComplete="current-password"
            autoFocus
            data-testid={ids.readinessPassword}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        )}
      </FormField>
      {failure ? (
        <Alert tone="error" size="sm" data-testid={ids.stepError}>
          <p>{errorText(failure, copy)}</p>
          {failure.hint ? <p>{failure.hint}</p> : null}
        </Alert>
      ) : null}
      <div>
        <Button
          type="submit"
          size="sm"
          variant="primary"
          loading={busy}
          disabled={password === ''}
          data-testid={ids.readinessApproveSubmit}
        >
          {text.approveSubmit}
        </Button>
      </div>
    </form>
  );
}
