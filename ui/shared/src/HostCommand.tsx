/**
 * HostCommand: one command to run on the product's host, which no page can run
 * itself: where to run it, and the exact command with a Copy button. It wraps
 * anywhere and one click selects all of it, so it can still be copied by hand
 * where the clipboard is missing or refuses.
 *
 * The product says why above it. Strings arrive translated.
 */
import { CopyButton, type CopyButtonProps } from './CopyButton.js';

export interface HostCommandProps extends Pick<CopyButtonProps, 'labels' | 'onError'> {
  command: string;
  /** "In a terminal", or "In PowerShell, run as administrator". */
  where: string;
  /** On the command itself; the line above it and the button add `-where` and `-copy`. */
  'data-testid'?: string;
}

export function HostCommand({
  command,
  where,
  'data-testid': testId = 'host-command',
  ...copyButton
}: HostCommandProps) {
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <p className="text-xs text-text-muted" data-testid={`${testId}-where`}>
        {where}
      </p>
      <div className="flex min-w-0 items-center gap-2 rounded border border-surface-border bg-surface-raised px-3 py-2">
        <code
          className="min-w-0 flex-1 select-all wrap-anywhere font-mono text-xs text-text-primary"
          data-testid={testId}
        >
          {command}
        </code>
        <CopyButton {...copyButton} text={command} data-testid={`${testId}-copy`} />
      </div>
    </div>
  );
}
