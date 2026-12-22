/**
 * Select: a native <select>, themed.
 *
 * Native on purpose: the platform's picker is the one that works with a phone
 * keyboard, a screen reader and type-ahead. What it fixes is seed's un-themed
 * selects: the face takes the surface tokens and the border the 3:1
 * `surface-border`, and the chevron is drawn here, not left to the browser.
 * The popup's own colours follow `color-scheme`, which the shared theme sets
 * per mode.
 *
 * `onValueChange(value)` is the way to listen in app code. The native `onChange`
 * (the event) is also passed through, for react-hook-form's `register`, which
 * reads `event.target`; use one or the other. `ref`, `name`, `id`, `data-testid`
 * and `aria-*` land on the `<select>`. Pair it with a FormField, which supplies
 * `id` and the aria props.
 *
 * Options come from the `options` array, from JSX children (`<option>`,
 * `<optgroup>`, or a fragment that maps them), or both: the array first. Use
 * children when the list is built in JSX (grouped, or with per-option
 * attributes the array does not carry).
 */
import { ChevronDown } from 'lucide-react';
import type { ReactNode, Ref, SelectHTMLAttributes } from 'react';
import { cx } from './cx.js';
import type { ControlSize } from './Input.js';

export interface SelectOption {
  value: string;
  label: string;
  disabled?: boolean;
}

/** `size` is the control height (as Input's), not the native visible-row count. */
export interface SelectProps extends Omit<SelectHTMLAttributes<HTMLSelectElement>, 'size'> {
  size?: ControlSize;
  options?: readonly SelectOption[];
  /** `<option>` and `<optgroup>` elements, after any `options`. */
  children?: ReactNode;
  /** The chosen option's value, as seed's callers pass it. */
  onValueChange?: (value: string) => void;
  /** A disabled first option shown while nothing is chosen. */
  placeholder?: string;
  ref?: Ref<HTMLSelectElement>;
}

export function Select({
  options = [],
  children,
  placeholder,
  onValueChange,
  onChange,
  className,
  size = 'md',
  ref,
  ...rest
}: SelectProps) {
  return (
    <div className="relative w-full">
      <select
        ref={ref}
        className={cx(
          'pointer-coarse:min-h-11',
          size === 'sm' ? 'min-h-8 py-1 pl-2.5 pr-8' : 'min-h-10 py-2 pl-3 pr-9',
          'w-full min-w-0 appearance-none truncate rounded-lg border border-surface-border bg-surface-raised text-sm text-text-primary hover:bg-surface-hover focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand-primary disabled:cursor-not-allowed disabled:bg-surface-sunken disabled:text-text-disabled aria-[invalid=true]:border-status-error',
          className,
        )}
        onChange={(event) => {
          onChange?.(event);
          onValueChange?.(event.target.value);
        }}
        {...rest}
      >
        {placeholder ? (
          <option value="" disabled>
            {placeholder}
          </option>
        ) : null}
        {options.map((option) => (
          <option key={option.value} value={option.value} disabled={option.disabled}>
            {option.label}
          </option>
        ))}
        {children}
      </select>
      <ChevronDown
        className={cx(
          'pointer-events-none absolute top-1/2 h-4 w-4 -translate-y-1/2 text-text-muted',
          size === 'sm' ? 'right-2.5' : 'right-3',
        )}
        aria-hidden="true"
      />
    </div>
  );
}
