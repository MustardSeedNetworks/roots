import { Alert } from '@mustardseednetworks/ui-shared/Alert';
import { Button } from '@mustardseednetworks/ui-shared/Button';
import { RadioGroup } from '@mustardseednetworks/ui-shared/RadioGroup';
import type { FormEvent } from 'react';
import { isUpdatesChoice, type UpdatesChoice } from '../firstrun.js';
import type { SetupCopy, SetupTestIds } from './adapter.js';

interface UpdatesStepProps {
  value: UpdatesChoice;
  onChange(value: UpdatesChoice): void;
  busy: boolean;
  /** A claim failure that is not a field of the account step. */
  error: string | undefined;
  hint: string | undefined;
  onBack(): void;
  /** Claims the install with the account and this choice. */
  onSubmit(): void;
  copy: SetupCopy;
  ids: SetupTestIds;
}

export function UpdatesStep({
  value,
  onChange,
  busy,
  error,
  hint,
  onBack,
  onSubmit,
  copy,
  ids,
}: UpdatesStepProps) {
  const text = copy.updates;
  const submit = (event: FormEvent) => {
    event.preventDefault();
    onSubmit();
  };
  return (
    <form onSubmit={submit} className="flex flex-col gap-4">
      <RadioGroup
        label={text.label}
        name="updates"
        value={value}
        onValueChange={(v) => {
          if (isUpdatesChoice(v)) onChange(v);
        }}
        disabled={busy}
        options={[
          {
            value: 'on',
            label: text.on,
            description: text.onDescription,
            'data-testid': ids.updatesOn,
          },
          {
            value: 'off',
            label: text.off,
            description: text.offDescription,
            'data-testid': ids.updatesOff,
          },
        ]}
      />
      {error ? (
        <Alert tone="error" data-testid={ids.stepError}>
          <p>{error}</p>
          {hint ? <p>{hint}</p> : null}
        </Alert>
      ) : null}
      <div className="flex gap-3">
        <Button onClick={onBack} disabled={busy} data-testid={ids.updatesBack}>
          {copy.back}
        </Button>
        <Button type="submit" variant="primary" loading={busy} data-testid={ids.updatesSubmit}>
          {text.submit}
        </Button>
      </div>
    </form>
  );
}
