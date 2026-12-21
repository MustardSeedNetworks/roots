/**
 * The whole screen while a daemon restarts: what is happening, then `onBack`
 * once /__version answers with a different startedAt. Waiting has an end:
 * after two minutes it says what to check, and can keep waiting.
 */
import { Alert } from '@mustardseednetworks/ui-shared/Alert';
import { Button } from '@mustardseednetworks/ui-shared/Button';
import { type ReactElement, useEffect, useState } from 'react';
import { waitForRestart } from './restart.js';

/** After this long without the restarted daemon, the operator is told what to check. */
export const GIVE_UP_AFTER_MS = 120_000;

/** The abort reason the deadline gives the wait. */
const GAVE_UP = Symbol('gave up');

/** Every visible string, already translated. */
export interface RestartProgressCopy {
  restarting: string;
  restartingDetail: string;
  /** Shown once the wait gives up. */
  slowMessage: string;
  /** What to check, such as whether the service is running. */
  slowHint: string;
  keepWaiting: string;
}

export interface RestartProgressProps {
  /** startedAt of the daemon that was asked to restart. */
  since: string;
  /** One GET of /__version through the product's fetch, honouring signal. */
  probe: (signal: AbortSignal) => Promise<Response>;
  /** The restarted daemon answers: every session has ended, so sign in. */
  onBack: () => void;
  copy: RestartProgressCopy;
}

export function RestartProgress({
  since,
  probe,
  onBack,
  copy,
}: RestartProgressProps): ReactElement {
  const [gaveUp, setGaveUp] = useState(false);

  useEffect(() => {
    if (gaveUp) return;
    const controller = new AbortController();
    const deadline = setTimeout(() => controller.abort(GAVE_UP), GIVE_UP_AFTER_MS);
    waitForRestart({ since, probe, signal: controller.signal }).then(
      () => onBack(),
      (reason: unknown) => {
        // Unmounting aborts too; only the deadline gives up.
        if (reason === GAVE_UP) setGaveUp(true);
      },
    );
    return () => {
      clearTimeout(deadline);
      controller.abort();
    };
  }, [since, probe, onBack, gaveUp]);

  return (
    <main
      className="fixed inset-0 z-50 grid place-items-center bg-surface-base px-4 text-text-primary"
      data-testid="restart-progress"
    >
      <div className="flex w-full max-w-md flex-col gap-4">
        {gaveUp ? (
          <>
            <Alert tone="warning" title={copy.slowMessage} data-testid="restart-progress-slow">
              {copy.slowHint}
            </Alert>
            <div>
              <Button onClick={() => setGaveUp(false)} data-testid="restart-progress-keep-waiting">
                {copy.keepWaiting}
              </Button>
            </div>
          </>
        ) : (
          <>
            <p
              role="status"
              className="text-lg font-semibold"
              data-testid="restart-progress-status"
            >
              {copy.restarting}
            </p>
            <p className="text-sm text-text-muted">{copy.restartingDetail}</p>
          </>
        )}
      </div>
    </main>
  );
}
