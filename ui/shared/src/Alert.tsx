/**
 * Alert: an inline message that stays on the page (a Toast is the transient
 * one). Tone is one of the status four; the icon and the text carry it as well
 * as the colour. `error` and `warning` announce at once (`role="alert"`),
 * `success` and `info` politely (`role="status"`).
 *
 * `size="sm"` is the in-card form: seed's dashboard cards hand-roll a padded,
 * tinted `role="alert"` block with 12px text for a failed probe, and this is it,
 * tighter padding and no title. A card whose whole body is an error or a loading
 * state uses Card's own `error` and `loading`; use an Alert for a message that sits
 * beside content.
 *
 * `action` is one control after the message, a retry or a link to the page
 * that fixes it, so a product does not hand-roll a banner to get one (stem's
 * RoleGuard and DaemonUnreachableBanner did). Pass a `Button size="sm"` or a
 * `ButtonLink`.
 *
 * `live="polite"` turns a warning or error into `role="status"`. Use it for a
 * message that is part of the page as it loads (no permission here, the
 * daemon was down when the page opened): `role="alert"` would interrupt the
 * screen reader on every visit for something the user did not just do.
 */
import { CircleCheck, CircleX, Info, TriangleAlert, X } from 'lucide-react';
import type { ReactNode } from 'react';
import { Button } from './Button.js';
import { cx } from './cx.js';

export type AlertTone = 'success' | 'warning' | 'error' | 'info';

interface AlertBaseProps {
  tone: AlertTone;
  title?: string;
  children: ReactNode;
  /** `sm` for inside a card. */
  size?: 'md' | 'sm';
  /** One control after the message, e.g. a retry Button. */
  action?: ReactNode;
  /** `polite` announces a warning or error as a status instead of interrupting. */
  live?: 'assertive' | 'polite';
  className?: string;
  'data-testid'?: string;
}

/** A dismissible Alert must name its dismiss button. */
export type AlertProps = AlertBaseProps &
  ({ onDismiss: () => void; dismissLabel: string } | { onDismiss?: never; dismissLabel?: never });

const tones = {
  success: {
    box: 'border-status-success/30 bg-status-success/10',
    icon: 'text-status-success-strong',
    Icon: CircleCheck,
  },
  warning: {
    box: 'border-status-warning/30 bg-status-warning/10',
    icon: 'text-status-warning-strong',
    Icon: TriangleAlert,
  },
  error: {
    box: 'border-status-error/30 bg-status-error/10',
    icon: 'text-status-error-strong',
    Icon: CircleX,
  },
  info: {
    box: 'border-status-info/30 bg-status-info/10',
    icon: 'text-status-info-strong',
    Icon: Info,
  },
} as const;

export function Alert({
  tone,
  title,
  children,
  size = 'md',
  action,
  live,
  onDismiss,
  dismissLabel,
  className,
  'data-testid': testId,
}: AlertProps) {
  const { box, icon, Icon } = tones[tone];
  const compact = size === 'sm';
  return (
    <div
      role={
        (live ?? (tone === 'error' || tone === 'warning' ? 'assertive' : 'polite')) === 'assertive'
          ? 'alert'
          : 'status'
      }
      data-tone={tone}
      data-testid={testId}
      className={cx(
        'flex items-start rounded-lg border text-text-primary',
        compact ? 'gap-2 p-2 text-xs' : 'gap-3 p-3 text-sm',
        box,
        className,
      )}
    >
      <Icon className={cx('mt-0.5 h-4 w-4 shrink-0', icon)} aria-hidden="true" />
      {/* The action sits beside the message while the message keeps 16rem, and
          under it on a phone. */}
      <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-2">
        <div className="min-w-0 grow basis-64 break-words">
          {title ? <p className="font-semibold">{title}</p> : null}
          <div className="text-text-secondary">{children}</div>
        </div>
        {action ? <div className="max-w-full">{action}</div> : null}
      </div>
      {onDismiss ? (
        <Button
          variant="ghost"
          size="xs"
          iconOnly
          icon={<X className="h-4 w-4" />}
          onClick={onDismiss}
          aria-label={dismissLabel}
          className="shrink-0"
        />
      ) : null}
    </div>
  );
}
