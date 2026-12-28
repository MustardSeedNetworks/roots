/**
 * StatusRollup: the one band that answers "is anything wrong". Any page that
 * can be wrong opens with this rather than with stat cards.
 *
 * The `unknown` state exists because the alternative is worse than useless. A
 * rollup that renders zeros when its source failed says "nothing is wrong" at
 * the exact moment nobody can tell, so `unknown` refuses to print the figures
 * and shows em dashes instead. That is enforced here rather than left to each
 * caller: a caller under pressure should not be able to produce a reassuring
 * screen by accident.
 */
import type { ReactNode } from 'react';

export type RollupState = 'ok' | 'warn' | 'crit' | 'unknown' | 'idle';

export interface RollupFigure {
  label: string;
  /** Rendered in the figure face. Ignored when the rollup state is unknown. */
  value: string;
}

export interface StatusRollupProps {
  state: RollupState;
  /** The kicker word for each state, in the operator's language. */
  stateLabels: Readonly<Record<RollupState, string>>;
  /** A sentence that names the problem, not a category. */
  headline: string;
  /** One paragraph of what to do about it. */
  body?: string;
  /** Up to four. More than four stops being a summary. */
  figures?: readonly RollupFigure[];
  actions?: ReactNode;
  className?: string;
}

/**
 * `ok` is deliberately calm: a status edge and a dot, no green banner. Nothing
 * being wrong is the normal case and should not compete for attention with the
 * case that is.
 */
const STATE_STYLES: Record<
  RollupState,
  { edge: string; dot: string; kicker: string; wash: string }
> = {
  // Idle is nothing running: a still dot, so it does not read as activity.
  idle: {
    edge: 'bg-text-muted',
    dot: 'bg-text-muted',
    kicker: 'text-text-secondary',
    wash: '',
  },
  ok: {
    edge: 'bg-status-success',
    dot: 'bg-status-success',
    kicker: 'text-status-success-strong',
    wash: '',
  },
  warn: {
    edge: 'bg-status-warning',
    dot: 'bg-status-warning',
    kicker: 'text-status-warning-strong',
    wash: 'bg-status-warning/5',
  },
  crit: {
    edge: 'bg-status-error',
    dot: 'bg-status-error',
    kicker: 'text-status-error-strong',
    wash: 'bg-status-error/5',
  },
  unknown: {
    edge: 'bg-text-muted',
    dot: 'bg-text-muted',
    kicker: 'text-text-muted',
    wash: '',
  },
};

export function StatusRollup({
  state,
  stateLabels,
  headline,
  body,
  figures = [],
  actions,
  className = '',
}: StatusRollupProps) {
  const styles = STATE_STYLES[state];
  const shown = figures.slice(0, 4);

  return (
    <section
      data-state={state}
      data-testid="status-rollup"
      aria-live="polite"
      className={`relative overflow-hidden rounded-[18px] border border-hairline bg-surface-raised ${styles.wash} ${className}`}
    >
      {/* 3px status edge down the left. */}
      <span aria-hidden="true" className={`absolute inset-y-0 left-0 w-[3px] ${styles.edge}`} />

      <div className="flex flex-col gap-6 p-6 pl-7 lg:flex-row lg:items-start lg:justify-between">
        <div className="min-w-0 lg:flex-1">
          <p className="kicker flex items-center gap-2">
            {/* motion-safe: the pulse is decoration, and a reader who has asked
                for less motion should not have to watch it to read the state. */}
            <span
              aria-hidden="true"
              className={`h-2 w-2 rounded-full ${state === 'idle' ? '' : 'motion-safe:animate-pulse'} ${styles.dot}`}
            />
            <span className={styles.kicker}>{stateLabels[state]}</span>
          </p>
          {/* Both can hold a name that a person chose, without a space to wrap at. */}
          <h2 className="mt-2 break-words text-xl font-semibold leading-snug text-text-primary">
            {headline}
          </h2>
          {body ? (
            <p className="mt-2 max-w-prose break-words text-sm text-text-secondary">{body}</p>
          ) : null}
          {actions ? <div className="mt-4 flex flex-wrap gap-2">{actions}</div> : null}
        </div>

        {shown.length > 0 ? (
          <dl className="flex min-w-0 flex-wrap gap-x-10 gap-y-4 lg:max-w-[55%]">
            {shown.map((figure) => (
              // dt must precede dd; the column is reversed so the figure reads first.
              <div key={figure.label} className="flex min-w-0 max-w-full flex-col-reverse gap-2">
                <dt className="kicker">{figure.label}</dt>
                <dd className="figure break-words text-2xl font-bold leading-none text-text-primary">
                  {state === 'unknown' ? '—' : figure.value}
                </dd>
              </div>
            ))}
          </dl>
        ) : null}
      </div>
    </section>
  );
}
