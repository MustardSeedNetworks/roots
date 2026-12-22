/**
 * Input and Textarea: native controls, themed. seed, stem and niac each carry
 * their own with a built-in label; here the label, hint and error belong to
 * FormField, which supplies `id` and the aria props to spread on the control:
 *
 *   <FormField label="Name">{(control) => <Input {...control} value={v} onChange={...} />}</FormField>
 *
 * Every native attribute passes through to the input (`id`, `name`,
 * `data-testid`, `aria-*`, `autoComplete`, `inputMode`...), and `ref` is the
 * input's, so react-hook-form's `{...register('name')}` works unchanged.
 */
import type { InputHTMLAttributes, Ref } from 'react';
import { cx } from './cx.js';

/**
 * The control height scale shared with Button: `sm` is 32px and `md` 40px, so
 * an Input beside a Button of the same size lines up. Both set 14px type.
 */
export type ControlSize = 'sm' | 'md';

const controlBase =
  'w-full min-w-0 rounded-lg border border-surface-border bg-surface-raised text-sm text-text-primary placeholder:text-text-muted hover:bg-surface-hover focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand-primary disabled:cursor-not-allowed disabled:bg-surface-sunken disabled:text-text-disabled aria-[invalid=true]:border-status-error';

const controlSizes: Record<ControlSize, string> = {
  sm: 'min-h-8 px-2.5 py-1 pointer-coarse:min-h-11',
  md: 'min-h-10 px-3 py-2 pointer-coarse:min-h-11',
};

/** The look of a text control at a size. */
export function controlClass(size: ControlSize): string {
  return cx(controlBase, controlSizes[size]);
}

/** `size` is the control height, not the native character width (use CSS for width). */
export interface InputProps extends Omit<InputHTMLAttributes<HTMLInputElement>, 'size'> {
  size?: ControlSize;
  ref?: Ref<HTMLInputElement>;
}

export function Input({ className, type = 'text', size = 'md', ref, ...rest }: InputProps) {
  return <input ref={ref} type={type} className={cx(controlClass(size), className)} {...rest} />;
}
