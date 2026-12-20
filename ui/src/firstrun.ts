// First-run setup and password recovery wire contract, the same in every
// product (roots setupcode.Status / CompleteRequest and recovery.Status /
// CompleteRequest). Routes: GET /api/v1/setup/status, POST
// /api/v1/setup/complete, GET /api/v1/recovery/status, POST
// /api/v1/recovery/complete, and passkey recovery (recovery.PasskeyGrant /
// PasskeyCompleteRequest): POST /api/v1/recovery/passkey/{begin,finish,complete}.

import { type HostStep, isHostStep } from './hoststep.js';

/** The update choice at setup: `off` is the air-gapped choice and never calls out. */
export type UpdatesChoice = 'on' | 'off';

/** Validates an update choice. */
export function isUpdatesChoice(value: unknown): value is UpdatesChoice {
  return value === 'on' || value === 'off';
}

/** GET /api/v1/setup/status. A claimed install answers only `{ needsSetup: false }`. */
export interface SetupStatus {
  needsSetup: boolean;
  /** The name the form starts with while setup is pending. */
  defaultUsername?: string;
  /** How an administrator on the host reads the one-time setup code. */
  setupCodeStep?: HostStep;
  /** RFC 3339 time the outstanding code stops working. */
  expiresAt?: string;
  /** The update choice the form pre-selects. */
  defaultUpdates?: UpdatesChoice;
}

/** POST /api/v1/setup/complete. */
export interface SetupCompleteRequest {
  code: string;
  username: string;
  password: string;
  updates: UpdatesChoice;
}

/** GET /api/v1/recovery/status. */
export interface RecoveryStatus {
  /** A recovery token is outstanding. */
  active: boolean;
  /** How to ask for a token: create the trigger file on the host. */
  triggerStep?: HostStep;
  /** How to read the outstanding token, while one is. */
  tokenStep?: HostStep;
  /** RFC 3339 time the outstanding token stops working. */
  expiresAt?: string;
}

/** POST /api/v1/recovery/complete. */
export interface RecoveryCompleteRequest {
  token: string;
  password: string;
}

/** POST /api/v1/recovery/passkey/finish: a passkey proof's grant (roots recovery.PasskeyGrant). */
export interface PasskeyRecoveryGrant {
  grant: string;
  /** RFC 3339 time the grant stops working. */
  expiresAt: string;
}

/** POST /api/v1/recovery/passkey/complete. */
export interface PasskeyRecoveryCompleteRequest {
  grant: string;
  password: string;
}

function optional(value: unknown, check: (v: unknown) => boolean): boolean {
  return value === undefined || check(value);
}

function isTime(value: unknown): boolean {
  return typeof value === 'string' && !Number.isNaN(Date.parse(value));
}

/** Validates a setup status response. */
export function isSetupStatus(value: unknown): value is SetupStatus {
  if (typeof value !== 'object' || value === null) return false;
  const { needsSetup, defaultUsername, setupCodeStep, expiresAt, defaultUpdates } = value as Record<
    string,
    unknown
  >;
  return (
    typeof needsSetup === 'boolean' &&
    optional(defaultUsername, (v) => typeof v === 'string') &&
    optional(setupCodeStep, isHostStep) &&
    optional(expiresAt, isTime) &&
    optional(defaultUpdates, isUpdatesChoice)
  );
}

/** Validates a recovery status response. */
export function isRecoveryStatus(value: unknown): value is RecoveryStatus {
  if (typeof value !== 'object' || value === null) return false;
  const { active, triggerStep, tokenStep, expiresAt } = value as Record<string, unknown>;
  return (
    typeof active === 'boolean' &&
    optional(triggerStep, isHostStep) &&
    optional(tokenStep, isHostStep) &&
    optional(expiresAt, isTime)
  );
}

/** Validates a passkey recovery grant. */
export function isPasskeyRecoveryGrant(value: unknown): value is PasskeyRecoveryGrant {
  if (typeof value !== 'object' || value === null) return false;
  const { grant, expiresAt } = value as Record<string, unknown>;
  return typeof grant === 'string' && grant !== '' && isTime(expiresAt);
}

/**
 * Reads the setup code from a first-run link (`/setup#code=<code>`, roots
 * setupcode.Link) and clears it from the address bar and history, so the code
 * is not left in a bookmark or the back stack. Call it once when the setup
 * page loads, with `window.location` and `window.history`. Returns undefined
 * when the URL carries no code.
 */
export function takeSetupCode(
  location: Pick<Location, 'hash' | 'pathname' | 'search'>,
  history: Pick<History, 'replaceState' | 'state'>,
): string | undefined {
  const code = new URLSearchParams(location.hash.slice(1)).get('code');
  if (code === null) return undefined;
  history.replaceState(history.state, '', location.pathname + location.search);
  return code === '' ? undefined : code;
}
