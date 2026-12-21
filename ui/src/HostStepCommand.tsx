import { Button } from '@mustardseednetworks/ui-shared/Button';
import { useState } from 'react';
import type { HostStep } from './hoststep.js';

interface HostStepCommandProps {
  step: HostStep;
  /** Where to run the command, for each shell. */
  where: Record<HostStep['shell'], string>;
  copyLabel: string;
  copiedLabel: string;
  testId: string;
  copyTestId: string;
}

/** A host-only step: where to run it, the exact command, and a copy button. */
export function HostStepCommand({
  step,
  where,
  copyLabel,
  copiedLabel,
  testId,
  copyTestId,
}: HostStepCommandProps) {
  const [copied, setCopied] = useState(false);
  // A missing or refusing clipboard changes nothing: the command stays
  // selectable text to copy by hand.
  const copy = () => {
    navigator.clipboard?.writeText(step.command).then(
      () => setCopied(true),
      () => undefined,
    );
  };
  return (
    <div data-testid={testId} className="flex max-w-2xl flex-col gap-2">
      <p className="text-sm text-text-secondary">{where[step.shell]}</p>
      <div className="flex items-start gap-2">
        <pre className="min-w-0 flex-1 select-all whitespace-pre-wrap break-all rounded-lg bg-surface-sunken p-3 text-xs text-text-primary">
          <code>{step.command}</code>
        </pre>
        <Button variant="secondary" size="sm" onClick={copy} data-testid={copyTestId}>
          {copied ? copiedLabel : copyLabel}
        </Button>
      </div>
    </div>
  );
}
