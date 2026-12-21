/**
 * Spinner: the one busy indicator. Products had hand-rolled border rings and
 * lucide icons at different sizes and colours beside the shared PageLoader and
 * Button `loading`; those two now render this.
 *
 * `size` is `sm` (16px, inline with 14px text and inside a Button), `md`
 * (24px) or `lg` (32px, a page or panel). Without `label` it is decoration
 * (`aria-hidden`), for a spot where the surrounding text or `aria-busy`
 * already says what is happening. With `label` it is a `role="status"` region
 * that announces the label, which stays visually hidden.
 *
 * It takes the text colour, so it reads inside a primary Button; give it
 * `text-brand-primary` on a page. The spin honours reduced motion
 * (`motion-safe:`).
 */
import { LoaderCircle } from 'lucide-react';
import { cx } from './cx.js';

export type SpinnerSize = 'sm' | 'md' | 'lg';

export interface SpinnerProps {
  size?: SpinnerSize;
  /** Announced, visually hidden. Omit when nearby text already says it. */
  label?: string;
  className?: string;
}

const sizes: Record<SpinnerSize, string> = {
  sm: 'h-4 w-4',
  md: 'h-6 w-6',
  lg: 'h-8 w-8',
};

export function Spinner({ size = 'sm', label, className }: SpinnerProps) {
  const icon = (
    <LoaderCircle
      aria-hidden="true"
      data-testid="spinner"
      className={cx(
        'shrink-0 motion-safe:animate-spin',
        sizes[size],
        label ? undefined : className,
      )}
    />
  );
  if (!label) return icon;
  return (
    <span role="status" className={cx('inline-flex', className)}>
      {icon}
      <span className="sr-only">{label}</span>
    </span>
  );
}
