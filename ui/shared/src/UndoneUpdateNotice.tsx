/**
 * UndoneUpdateNotice: a release whose update failed on this computer and was
 * undone, why, and what happens to it next.
 *
 * The server says whether automatic updates leave the release alone (`held`)
 * and until when; neither follows from `cause` or from the last attempt. In
 * Check mode nothing is installed by itself, and with updates off there is no
 * Install either, so `mode` decides whether the notice says what comes next.
 *
 * The service's last log lines are for a role that may install updates: pass
 * `loadLog` only then, and have the server refuse anyone else. They are the
 * service's words, shown as text.
 *
 * Every visible string is a prop, already translated.
 */
import { type ReactNode, useEffect, useState } from 'react';
import { Alert } from './Alert.js';

const causes = [
  'start_limit',
  'start_silent',
  'cut_short',
  'no_room',
  'no_data_room',
  'failed',
] as const;

export type UndoneUpdateCause = (typeof causes)[number];

export type UndoneUpdateMode = 'off' | 'check' | 'automatic';

export interface UndoneUpdate {
  version: string;
  at: string;
  /** One that this page does not know is shown as `failed`. */
  cause: string;
  held: boolean;
  /** When automatic updates try it again; absent while it waits for a newer release or for room. */
  until?: string | undefined;
}

export interface UndoneUpdateNoticeLabels {
  /** Names the release and when it was undone. */
  title: string;
  causes: Record<UndoneUpdateCause, string>;
  /** Held without a date: what ends the hold. */
  waitsForNewer: string;
  /** Held for want of room: how much has to be free (`room`), and for `no_data_room` where. */
  waitsForRoom: string;
  /** Held until a date: what ends the hold. */
  waitsUntil: string;
  /** No longer held: the next automatic update tries it. */
  triedAgain: string;
  /** Nothing is installed by itself. */
  onRequestOnly: string;
  /** Heads the log lines. */
  log: string;
}

export interface UndoneUpdateNoticeProps {
  undone: UndoneUpdate;
  /** The update mode. With `off` the notice says only what happened. */
  mode: UndoneUpdateMode;
  labels: UndoneUpdateNoticeLabels;
  /** The service's last log lines, only for a role that may install updates. */
  loadLog?: (() => Promise<readonly string[]>) | undefined;
  /** Renders a failed `loadLog`. */
  renderLogError?: ((error: unknown) => ReactNode) | undefined;
  /** The product's own Install button, which asks for the password. */
  action?: ReactNode;
}

function nextStep(
  { cause, held, until }: UndoneUpdate,
  mode: UndoneUpdateMode,
  labels: UndoneUpdateNoticeLabels,
) {
  if (mode === 'off') return null;
  if (mode === 'check') return labels.onRequestOnly;
  if (!held) return labels.triedAgain;
  if (until) return labels.waitsUntil;
  return cause === 'no_room' || cause === 'no_data_room'
    ? labels.waitsForRoom
    : labels.waitsForNewer;
}

interface ServiceLogProps extends Pick<UndoneUpdateNoticeProps, 'renderLogError'> {
  loadLog: () => Promise<readonly string[]>;
  heading: string;
}

/** Mounted once per update, so it asks once. */
function ServiceLog({ loadLog, renderLogError, heading }: ServiceLogProps) {
  const [load] = useState(() => loadLog);
  const [lines, setLines] = useState<readonly string[]>([]);
  // `undefined` is "no failure": a rejection may carry any value, null included.
  const [failure, setFailure] = useState<{ error: unknown } | undefined>(undefined);

  useEffect(() => {
    let mounted = true;
    load().then(
      (loaded) => mounted && setLines(loaded),
      (error: unknown) => mounted && setFailure({ error }),
    );
    return () => {
      mounted = false;
    };
  }, [load]);

  if (failure) return renderLogError?.(failure.error);
  if (lines.length === 0) return null;
  return (
    <div data-testid="undone-update-log">
      <p>{heading}</p>
      <pre className="whitespace-pre-wrap break-words font-mono text-xs">{lines.join('\n')}</pre>
    </div>
  );
}

export function UndoneUpdateNotice({
  undone,
  mode,
  labels,
  loadLog,
  renderLogError,
  action,
}: UndoneUpdateNoticeProps) {
  const cause = causes.find((known) => known === undone.cause) ?? 'failed';
  const next = nextStep(undone, mode, labels);
  return (
    <Alert
      tone="warning"
      live="polite"
      title={labels.title}
      action={action}
      data-testid="undone-update"
    >
      <div className="space-y-1">
        <p data-testid="undone-update-cause">{labels.causes[cause]}</p>
        {next ? <p data-testid="undone-update-next">{next}</p> : null}
        {loadLog ? (
          <ServiceLog
            key={`${undone.version} ${undone.at}`}
            loadLog={loadLog}
            renderLogError={renderLogError}
            heading={labels.log}
          />
        ) : null}
      </div>
    </Alert>
  );
}
