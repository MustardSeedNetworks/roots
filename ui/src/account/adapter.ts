// Account security for the signed-in operator: passkeys, the password, the
// authenticator app and sign-out. Every change that weakens or replaces a
// factor takes the current password, which the adapter trades for the
// product's step-up grant (roots pkg/stepup) before the guarded request, so
// the server enforces recent authentication. Adapters own HTTP, CSRF and
// validation and reject with an ApiError: a wrong current password is
// `permission_denied` on field `password` (isStepUpPasswordWrong).
import type { ReactNode } from 'react';
import type { TotpEnrolment } from '../setup/adapter.js';

export interface PasskeyEntry {
  id: string;
  name: string;
  /** RFC 3339. */
  createdAt: string;
  /** RFC 3339, when the server tracks it. */
  lastUsedAt?: string;
}

export interface PasskeysCapability {
  list(signal: AbortSignal): Promise<readonly PasskeyEntry[]>;
  /** Steps up with the password and begins registration. */
  begin(password: string, signal: AbortSignal): Promise<PublicKeyCredentialCreationOptionsJSON>;
  /** Saves the verified credential under `name`. */
  finish(credential: RegistrationResponseJSON, name: string, signal: AbortSignal): Promise<void>;
  rename(id: string, name: string, signal: AbortSignal): Promise<void>;
  remove(id: string, password: string, signal: AbortSignal): Promise<void>;
}

export interface TotpAccountCapability {
  /** Whether an authenticator app is enrolled. */
  enabled(signal: AbortSignal): Promise<boolean>;
  /** Steps up with the password and begins enrolment. */
  begin(password: string, signal: AbortSignal): Promise<TotpEnrolment>;
  /** Resolves once the first code verified and the factor is saved. */
  confirm(code: string, signal: AbortSignal): Promise<void>;
  /** Removes the factor; the server checks the password and a current code. */
  remove(input: { password: string; code: string }, signal: AbortSignal): Promise<void>;
  renderQr?(uri: string): ReactNode;
}

/** For a product with API tokens, which a new password does not end by itself. */
export interface ApiTokensCapability {
  /** How many are in force; read each time the password form opens. */
  count(signal: AbortSignal): Promise<number>;
  /** Says that this many tokens keep working after the change. */
  staying(count: number): string;
  /** The checkbox that revokes them all with the change. */
  revokeAll: string;
  /** Its test id. */
  testId: string;
}

export interface AccountCopy {
  title: string;
  currentPassword: string;
  /** A field left empty. */
  required: string;
  cancel: string;
  /** A failed request that names no field. */
  rateLimited(seconds: number | undefined): string;
  /** The current password was wrong. */
  passwordWrong: string;
  password: {
    heading: string;
    newPassword: string;
    hint: string;
    change: string;
    save: string;
    /** Saved; the product says whether other sessions ended. */
    saved: string;
  };
  passkeys: {
    heading: string;
    intro: string;
    none: string;
    add: string;
    name: string;
    defaultName: string;
    save: string;
    created(at: Date): string;
    lastUsed(at: Date): string;
    rename: string;
    remove: string;
    /** Asks to confirm removal; the password stays as a way in. */
    removeConfirm(name: string): string;
    added: string;
    renamed: string;
    removed: string;
    cancelled: string;
    /** The page's address is not the product's passkey host name, for example an IP address. Name the product's public address setting, or localhost. */
    needsHostName: string;
    unsupported: string;
  };
  totp: {
    heading: string;
    on: string;
    off: string;
    setUp: string;
    secret: string;
    code: string;
    verify: string;
    remove: string;
    enabled: string;
    removed: string;
    /** A wrong authenticator code: field `code` on the refusal. */
    codeWrong: string;
  };
  signOut: {
    heading: string;
    button: string;
  };
}

export interface AccountTestIds {
  page: string;
  heading: string;
  error: string;
  success: string;
  currentPasswordInput: string;
  confirm: string;
  cancel: string;
  passwordChange: string;
  newPasswordInput: string;
  passkeysList: string;
  /** Prefix: each row is `${passkeyRow}-${id}`, and its buttons append `-rename` / `-remove`. */
  passkeyRow: string;
  passkeyNameInput: string;
  passkeyAdd: string;
  totpStatus: string;
  totpSetUp: string;
  totpRemove: string;
  totpSecret: string;
  totpCodeInput: string;
  signOut: string;
}

export interface AccountAdapter {
  /**
   * Changes the password; a policy refusal is 400 on field `newPassword`.
   * `revokeApiTokens` is set only when the operator ticked it, and the server
   * then revokes them in the same request.
   */
  changePassword(
    input: { currentPassword: string; newPassword: string; revokeApiTokens?: true },
    signal: AbortSignal,
  ): Promise<void>;
  /** Ends this session (POST auth/logout). */
  signOut(signal: AbortSignal): Promise<void>;
  passkeys?: PasskeysCapability;
  totp?: TotpAccountCapability;
  apiTokens?: ApiTokensCapability;
  copy: AccountCopy;
  testIds: AccountTestIds;
}

export interface AccountSecurityProps {
  adapter: AccountAdapter;
  /** The session ended: re-probe the gate. */
  onSignedOut(): void;
  /** The product draws the heading and frame, as its own sections have. */
  embedded?: boolean;
}
