// The readiness panel's product adapter: the transport, every string and every
// test ID. The panel never sees a session or step-up token; the product's
// capability owns HTTP or Connect, CSRF, validation and the step-up exchange,
// and rejects with an ApiError.
import type { ApproveTarget, ReadinessReport, ReadinessState } from '../readiness.js';

export interface ReadinessCapability {
  load(signal: AbortSignal): Promise<ReadinessReport>;
  /**
   * Trades the password for a step-up grant and calls the item's route or
   * procedure with it; the product decides how. Never retried: a retry counts
   * toward the lock and replays a spent grant. A wrong password rejects as
   * `isStepUpPasswordWrong`.
   */
  approve(target: ApproveTarget, password: string, signal: AbortSignal): Promise<void>;
}

export interface ReadinessPanelCopy {
  loading: string;
  retry: string;
  /** A rate-limited request; `seconds` is the server's Retry-After, when sent. */
  rateLimited(seconds: number | undefined): string;
  allReady: string;
  /** Under a report with open items. */
  pending: string;
  state: Record<ReadinessState, string>;
  /** Labels the installer's remedy on a missing item. */
  installer: string;
  approve: string;
  approvePassword: string;
  approveSubmit: string;
  /** Names the host OS a consent applies to (Go runtime.GOOS). */
  consentOn(os: string): string;
  openSettings: string;
  recheck: string;
}

export interface ReadinessPanelTestIds {
  /** Every row; the row also carries `data-item-id` and `data-state`. */
  item: string;
  approve: string;
  password: string;
  approveSubmit: string;
  recheck: string;
  /** A failed load or approval. */
  error: string;
  retry: string;
}
