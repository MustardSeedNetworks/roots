// The passkey recovery page's product adapter: transport, every string and
// every test ID. Adapters own HTTP, CSRF and response validation and reject
// with an ApiError. Answers the page relies on (roots pkg/recovery):
// finish refuses a passkey no account holds with 401 `unauthenticated`;
// complete refuses a spent or expired grant with 401 `unauthenticated` and a
// password the policy rejects with 400 `invalid_input`, field `password`.
import type { PasskeyRecoveryCompleteRequest, PasskeyRecoveryGrant } from '../firstrun.js';

export interface PasskeyRecoveryCopy {
  title: string;
  intro: string;
  /** Starts the browser's passkey prompt. */
  start: string;
  /** Leaves recovery for sign-in. */
  cancel: string;
  password: string;
  passwordHint: string;
  submit: string;
  /** The password field left empty. */
  required: string;
  /** The new password is saved; every session has ended. */
  done: string;
  signIn: string;
  /** The passkey belongs to no account here: ask an administrator, or use the recovery file on the host. */
  noPasskey: string;
  /** The prompt closed without a passkey (cancelled, timed out, or none for this site), with the same fallback. */
  cancelled: string;
  /** The page's address is not the product's passkey host name, for example an IP address. Name the product's public address setting, or localhost. Give the same fallback. */
  needsHostName: string;
  /** This browser cannot use passkeys, with the same fallback. */
  unsupported: string;
  /** The passkey proof expired before the password was saved; prove it again. */
  grantExpired: string;
  /** A rate-limited request; `seconds` is the server's Retry-After, when sent. */
  rateLimited(seconds: number | undefined): string;
}

export interface PasskeyRecoveryTestIds {
  page: string;
  heading: string;
  start: string;
  cancel: string;
  passwordInput: string;
  submit: string;
  error: string;
  done: string;
  signIn: string;
}

export interface PasskeyRecoveryAdapter {
  /** POST recovery/passkey/begin: a discoverable ceremony's options. */
  begin(signal: AbortSignal): Promise<PublicKeyCredentialRequestOptionsJSON>;
  /** POST recovery/passkey/finish, validated with isPasskeyRecoveryGrant. */
  finish(
    credential: AuthenticationResponseJSON,
    signal: AbortSignal,
  ): Promise<PasskeyRecoveryGrant>;
  /** POST recovery/passkey/complete. Never retried: the grant is single use. */
  complete(request: PasskeyRecoveryCompleteRequest, signal: AbortSignal): Promise<void>;
  /** Back to sign-in, from Cancel or after the password is saved. */
  onSignIn(): void;
  copy: PasskeyRecoveryCopy;
  testIds: PasskeyRecoveryTestIds;
}
