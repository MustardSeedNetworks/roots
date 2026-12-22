/**
 * SegmentedControl: choose one of two to five short options that change the
 * view in place (My configs / Upload, Graph / Table). Native radio inputs under
 * a labelled fieldset, so the arrow keys, the single Tab stop and the screen
 * reader's "1 of 3" come from the platform. For switching between page
 * sections use SettingsTabs or navigation, not this.
 *
 * Labels wrap between words when the options do not fit on one line, and the
 * options in a row keep one height. Each starts at its longest word, so an
 * option moves to a second row only when even that does not fit.
 *
 * An option's `data-testid` lands on its label, not the radio: the radio is
 * visually hidden, so a pointer click has to land on the label. Assert the
 * choice through the radio role, or Playwright's `toBeChecked()`, which
 * follows a label to its control.
 */
import { type ReactNode, useId } from 'react';
import { cx } from './cx.js';

export interface SegmentedOption {
  value: string;
  label: string;
  icon?: ReactNode;
  disabled?: boolean;
  'data-testid'?: string;
}

export interface SegmentedControlProps {
  options: readonly SegmentedOption[];
  value: string;
  onChange: (value: string) => void;
  /** Accessible name of the group, e.g. "View". */
  label: string;
  className?: string;
}

export function SegmentedControl({
  options,
  value,
  onChange,
  label,
  className,
}: SegmentedControlProps) {
  const name = useId();
  return (
    <fieldset
      className={cx(
        'inline-flex min-w-0 max-w-full flex-wrap rounded-lg border border-surface-border bg-surface-sunken p-0.5',
        className,
      )}
    >
      <legend className="sr-only">{label}</legend>
      {options.map((option) => (
        <label
          key={option.value}
          data-testid={option['data-testid']}
          className={cx(
            'relative inline-flex min-h-8 min-w-0 max-w-max grow basis-[min-content] items-center justify-center gap-1.5 rounded-md px-3 py-1 text-center text-sm font-medium leading-tight pointer-coarse:min-h-11 has-[:checked]:bg-surface-raised has-[:checked]:text-text-primary has-[:checked]:shadow-sm has-[:focus-visible]:outline has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-brand-primary',
            option.disabled
              ? 'cursor-not-allowed text-text-disabled'
              : 'cursor-pointer text-text-muted hover:text-text-primary',
          )}
        >
          <input
            type="radio"
            name={name}
            value={option.value}
            checked={option.value === value}
            disabled={option.disabled}
            onChange={() => onChange(option.value)}
            className="sr-only"
          />
          {option.icon ? (
            <span className="shrink-0" aria-hidden="true">
              {option.icon}
            </span>
          ) : null}
          <span className="min-w-0 break-words">{option.label}</span>
        </label>
      ))}
    </fieldset>
  );
}
