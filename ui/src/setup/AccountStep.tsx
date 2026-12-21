import { Button } from '@mustardseednetworks/ui-shared/Button';
import { FormField } from '@mustardseednetworks/ui-shared/FormField';
import { Input } from '@mustardseednetworks/ui-shared/Input';
import { type FormEvent, useState } from 'react';
import type { HostStep } from '../hoststep.js';
import type { SetupCopy, SetupTestIds } from './adapter.js';

export interface AccountValues {
  code: string;
  username: string;
  password: string;
}

/** A field the server refused on the claim, with its message. */
export type AccountErrors = Partial<Record<keyof AccountValues, string>>;

interface AccountStepProps {
  values: AccountValues;
  onChange(values: AccountValues): void;
  /** The code came from the first-run link and has not been refused. */
  codeFromLink: boolean;
  codeStep: HostStep | undefined;
  expiresAt: string | undefined;
  errors: AccountErrors;
  onContinue(): void;
  copy: SetupCopy;
  ids: SetupTestIds;
}

export function AccountStep({
  values,
  onChange,
  codeFromLink,
  codeStep,
  expiresAt,
  errors,
  onContinue,
  copy,
  ids,
}: AccountStepProps) {
  const text = copy.account;
  const [missing, setMissing] = useState<AccountErrors>({});
  const [copied, setCopied] = useState(false);
  // A missing or refusing clipboard changes nothing: the command stays
  // selectable text to copy by hand.
  const copyCommand = (command: string) => {
    navigator.clipboard?.writeText(command).then(
      () => setCopied(true),
      () => undefined,
    );
  };
  const shown: AccountErrors = { ...errors, ...missing };
  const set = (field: keyof AccountValues, value: string) => {
    setMissing((m) => ({ ...m, [field]: undefined }));
    onChange({ ...values, [field]: value });
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    const empty: AccountErrors = {};
    for (const field of ['code', 'username', 'password'] as const) {
      if (values[field].trim() === '') empty[field] = text.required;
    }
    setMissing(empty);
    if (Object.keys(empty).length === 0) onContinue();
  };
  return (
    <form noValidate onSubmit={submit} className="flex flex-col gap-4">
      <p className="text-sm text-text-secondary">{text.intro}</p>
      {codeFromLink ? (
        <p className="text-sm text-text-secondary">{text.codeFromLink}</p>
      ) : (
        <>
          {codeStep ? (
            <div data-testid={ids.codeStep} className="flex max-w-2xl flex-col gap-2">
              <p className="text-sm text-text-secondary">{text.codeStep[codeStep.shell]}</p>
              <div className="flex items-start gap-2">
                <pre className="min-w-0 flex-1 select-all whitespace-pre-wrap break-all rounded-lg bg-surface-sunken p-3 text-xs text-text-primary">
                  <code>{codeStep.command}</code>
                </pre>
                <Button
                  variant="secondary"
                  size="sm"
                  onClick={() => copyCommand(codeStep.command)}
                  data-testid={ids.codeStepCopy}
                >
                  {copied ? text.copied : text.copy}
                </Button>
              </div>
            </div>
          ) : null}
          <FormField label={text.code} required error={shown.code}>
            {(control) => (
              <Input
                {...control}
                data-testid={ids.codeInput}
                autoComplete="one-time-code"
                spellCheck={false}
                value={values.code}
                onChange={(e) => set('code', e.target.value)}
              />
            )}
          </FormField>
        </>
      )}
      {expiresAt ? (
        <p className="text-xs text-text-muted">{text.expires(new Date(expiresAt))}</p>
      ) : null}
      <FormField label={text.username} required error={shown.username}>
        {(control) => (
          <Input
            {...control}
            data-testid={ids.usernameInput}
            autoComplete="username"
            autoCapitalize="none"
            spellCheck={false}
            value={values.username}
            onChange={(e) => set('username', e.target.value)}
          />
        )}
      </FormField>
      <FormField label={text.password} required hint={text.passwordHint} error={shown.password}>
        {(control) => (
          <Input
            {...control}
            type="password"
            data-testid={ids.passwordInput}
            autoComplete="new-password"
            value={values.password}
            onChange={(e) => set('password', e.target.value)}
          />
        )}
      </FormField>
      <div>
        <Button type="submit" variant="primary" data-testid={ids.accountContinue}>
          {copy.continue}
        </Button>
      </div>
    </form>
  );
}
