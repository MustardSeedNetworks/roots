// Sign-in, file-trigger recovery and the auth gate: product adapters for
// transport, every string and every test ID. Adapters own HTTP, CSRF, cookies,
// response validation and the session, and reject with an ApiError. The
// screens never see a session token; a password or code leaves their state
// once it is sent.
import type { ReactNode } from 'react';
import type { RecoveryCompleteRequest, RecoveryStatus } from '../firstrun.js';
import type { HostShell } from '../hoststep.js';

/** The answer to a correct username and password. */
export type PasswordSignIn =
  | { status: 'signed-in' }
  /** A second factor is due: `challenge` is the server's one-time MFA token. */
  | { status: 'totp-required'; challenge: string };

export interface PasskeySignIn {
  /** POST the discoverable ceremony's begin route. */
  begin(signal: AbortSignal): Promise<PublicKeyCredentialRequestOptionsJSON>;
  /** POST its finish route; resolves once the session is established. A passkey no account holds rejects 401 `unauthenticated`. */
  finish(credential: AuthenticationResponseJSON, signal: AbortSignal): Promise<void>;
}

export interface SignInCopy {
  title: string;
  username: string;
  password: string;
  submit: string;
  /** A field left empty. */
  required: string;
  /** Wrong username or password: one sentence for both, so neither is confirmed. */
  invalid: string;
  forgotPassword: string;
  passkey: string;
  /** The passkey belongs to no account here. */
  passkeyUnknown: string;
  /** The prompt closed without a passkey (cancelled, timed out, or none for this site). */
  passkeyCancelled: string;
  /** The page's address is not the product's passkey host name, for example an IP address. Name the product's public address setting, or localhost. */
  passkeyNeedsHostName: string;
  totpTitle: string;
  totpIntro: string;
  totpCode: string;
  totpSubmit: string;
  /** Back from the code step to the password form. */
  totpBack: string;
  /**
   * A wrong code. The challenge is spent, so the form returns to the password
   * step; say so, e.g. "That code was wrong. Enter your password and a new code."
   */
  totpInvalid: string;
  /** The MFA challenge expired; sign in again. */
  totpExpired: string;
  /** A rate-limited or locked attempt; `seconds` is the server's Retry-After, when sent. */
  rateLimited(seconds: number | undefined): string;
}

export interface SignInTestIds {
  page: string;
  heading: string;
  notice: string;
  usernameInput: string;
  passwordInput: string;
  submit: string;
  forgotPassword: string;
  passkey: string;
  totpCodeInput: string;
  totpSubmit: string;
  totpBack: string;
  error: string;
}

export interface SignInAdapter {
  /**
   * POST auth/login. Wrong credentials reject 401 `unauthenticated`; a
   * rate-limited or locked account rejects `rate_limited` with Retry-After.
   */
  password(
    input: { username: string; password: string },
    signal: AbortSignal,
  ): Promise<PasswordSignIn>;
  /**
   * POST auth/login/totp. The challenge is redeemed once: a wrong code
   * spends it too (one password buys one guess), and rejects 401
   * `unauthenticated` with field `code`, after which SignIn asks for the
   * password again. Any other 401 means the challenge expired or was spent.
   */
  totp(input: { challenge: string; code: string }, signal: AbortSignal): Promise<void>;
  /** Passkey sign-in, when the product has it. */
  passkey?: PasskeySignIn;
  copy: SignInCopy;
  testIds: SignInTestIds;
}

export interface SignInProps {
  adapter: SignInAdapter;
  /** The session is established. */
  onSignedIn(): void;
  /** Opens recovery; without it there is no "Forgot password" link. */
  onForgotPassword?: () => void;
  /** Why the operator is here (session expired, password reset), in the product's words. */
  notice?: string;
  /** Product-owned extras under the form: SSO buttons, the certificate trust link. */
  extras?: ReactNode;
}

export interface FileRecoveryCopy {
  title: string;
  /** Explains the two host steps and that recovery clears second factors and sessions. */
  intro: string;
  /** Where to run the trigger command, per shell. */
  triggerStep: Record<HostShell, string>;
  /** Where to run the command that prints the token, per shell. */
  tokenStep: Record<HostShell, string>;
  copy: string;
  copied: string;
  /** "The token stops working at …". */
  expires(at: Date): string;
  token: string;
  password: string;
  passwordHint: string;
  submit: string;
  required: string;
  /** The token is wrong, spent or expired. */
  tokenInvalid: string;
  done: string;
  signIn: string;
  /** Leaves recovery for sign-in. */
  cancel: string;
  /** Opens the passkey recovery page. */
  usePasskey: string;
  /** The status could not be read; the page keeps trying. */
  statusFailed: string;
  rateLimited(seconds: number | undefined): string;
}

export interface FileRecoveryTestIds {
  page: string;
  heading: string;
  triggerStep: string;
  triggerCopy: string;
  tokenStep: string;
  tokenCopy: string;
  expires: string;
  tokenInput: string;
  passwordInput: string;
  submit: string;
  cancel: string;
  usePasskey: string;
  statusError: string;
  error: string;
  done: string;
  signIn: string;
}

export interface FileRecoveryAdapter {
  /** GET recovery/status, validated with isRecoveryStatus. Polled while no token is outstanding. */
  status(signal: AbortSignal): Promise<RecoveryStatus>;
  /**
   * POST recovery/complete. A wrong, spent or expired token rejects with
   * field `token`; a password the policy refuses rejects 400 with field
   * `password`. Never retried: the token is single use.
   */
  complete(request: RecoveryCompleteRequest, signal: AbortSignal): Promise<void>;
  copy: FileRecoveryCopy;
  testIds: FileRecoveryTestIds;
}

export interface FileRecoveryProps {
  adapter: FileRecoveryAdapter;
  /** Back to sign-in, from Cancel or after the password is saved. */
  onSignIn(): void;
  /** Opens passkey recovery; without it there is no passkey button. */
  onUsePasskey?: () => void;
}

/** What the gate's probe found. */
export type GateState = 'setup' | 'signed-out' | 'signed-in';

export interface AuthGateCopy {
  checking: string;
  /** Nothing answered. */
  unreachable: string;
  /** Too many attempts; `seconds` is the server's Retry-After, when sent. */
  rateLimited(seconds: number | undefined): string;
  retry: string;
}

export interface AuthGateTestIds {
  checking: string;
  /** The failed-probe message, whatever the reason. */
  unreachable: string;
  retry: string;
}

export interface AuthGateAdapter {
  /**
   * Reads setup and session state (for example GET setup/status, then the
   * product's session probe). Rejects only when the daemon cannot answer.
   */
  probe(signal: AbortSignal): Promise<GateState>;
  copy: AuthGateCopy;
  testIds: AuthGateTestIds;
}
