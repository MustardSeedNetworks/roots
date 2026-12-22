/**
 * CopyButton: copies a text and says whether it worked. The clipboard is
 * missing on a page the browser does not trust (plain HTTP, a certificate
 * warning) and can refuse on any, so a copy that failed must not look like one
 * that worked, or like nothing at all.
 *
 * The outcome replaces the label for two seconds, and a screen reader hears it
 * from a status region beside the button: a changed button name is not
 * announced. Keep the text itself visible and selectable where you can, so a
 * refused copy still has a way out.
 *
 * Strings arrive translated. `onError` gets the browser's reason, for the
 * product's log.
 */
import { useEffect, useState } from 'react';
import { Button, type ButtonSize, type ButtonVariant } from './Button.js';

export interface CopyButtonLabels {
  /** "Copy", or what it copies: "Copy ID". */
  copy: string;
  copied: string;
  failed: string;
}

export interface CopyButtonProps {
  text: string;
  labels: CopyButtonLabels;
  variant?: ButtonVariant;
  size?: ButtonSize;
  onError?: (error: unknown) => void;
  className?: string;
  'data-testid'?: string;
}

/** How long the outcome stands in for the label. */
const OUTCOME_MS = 2000;

export function CopyButton({
  text,
  labels,
  variant = 'secondary',
  size = 'sm',
  onError,
  className,
  'data-testid': testId = 'copy-button',
}: CopyButtonProps) {
  // A new object per click, so copying again restarts the two seconds.
  const [outcome, setOutcome] = useState<{ result: 'copied' | 'failed' } | null>(null);

  useEffect(() => {
    if (outcome === null) return;
    const timer = setTimeout(() => setOutcome(null), OUTCOME_MS);
    return () => clearTimeout(timer);
  }, [outcome]);

  const copy = () => {
    // Reading a missing clipboard throws, so it fails the same way as a refusal.
    Promise.resolve()
      .then(() => navigator.clipboard.writeText(text))
      .then(
        () => setOutcome({ result: 'copied' }),
        (error: unknown) => {
          setOutcome({ result: 'failed' });
          onError?.(error);
        },
      );
  };

  return (
    <>
      {/* `off`: inside an alert, a changed label would have the whole alert read again. */}
      <Button
        variant={variant}
        size={size}
        onClick={copy}
        aria-live="off"
        data-testid={testId}
        {...(className === undefined ? {} : { className })}
      >
        {labels[outcome?.result ?? 'copy']}
      </Button>
      {/* Fixed, not `sr-only`'s absolute: with no positioned parent, absolute text
          escapes a scrolling list and lengthens the page by the whole list. */}
      <span role="status" className="sr-only fixed!">
        {outcome ? labels[outcome.result] : ''}
      </span>
    </>
  );
}
