/**
 * SearchInput: a filter box for a list or table. A search-typed input with a
 * magnifier and a clear button, named by `label` (there is no visible label, so
 * it is required). Controlled; `onValueChange` gets the text. Debounce in the
 * caller if the filter is expensive.
 */
import { Search, X } from 'lucide-react';
import type { Ref } from 'react';
import { Button } from './Button.js';
import { cx } from './cx.js';
import { type ControlSize, controlClass } from './Input.js';

export interface SearchInputProps {
  value: string;
  onValueChange: (value: string) => void;
  /** Accessible name, e.g. "Search devices". */
  label: string;
  /** Accessible name of the clear button, e.g. "Clear search". */
  clearLabel: string;
  placeholder?: string;
  /** Matches Input and Button: `sm` 32px, `md` 40px (default). */
  size?: ControlSize;
  className?: string;
  ref?: Ref<HTMLInputElement>;
}

export function SearchInput({
  value,
  onValueChange,
  label,
  clearLabel,
  placeholder,
  size = 'md',
  className,
  ref,
}: SearchInputProps) {
  const small = size === 'sm';
  return (
    <div className={cx('relative w-full max-w-md', className)}>
      <Search
        className={cx(
          'pointer-events-none absolute top-1/2 h-4 w-4 -translate-y-1/2 text-text-muted',
          small ? 'left-2.5' : 'left-3',
        )}
        aria-hidden="true"
      />
      <input
        ref={ref}
        type="search"
        value={value}
        placeholder={placeholder}
        aria-label={label}
        onChange={(event) => onValueChange(event.target.value)}
        className={cx(
          controlClass(size),
          small ? 'pl-8 pr-8' : 'pl-9 pr-9',
          '[&::-webkit-search-cancel-button]:appearance-none',
        )}
      />
      {value === '' ? null : (
        <span className="absolute right-1 top-1/2 flex -translate-y-1/2">
          <Button
            variant="ghost"
            size={small ? 'xs' : 'sm'}
            iconOnly
            icon={<X className="h-4 w-4" />}
            onClick={() => onValueChange('')}
            aria-label={clearLabel}
          />
        </span>
      )}
    </div>
  );
}
