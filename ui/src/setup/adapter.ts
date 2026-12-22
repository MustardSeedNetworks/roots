// The first-run wizard's product adapter: the transport, the optional
// capabilities, every string and every test ID. The wizard holds no product
// copy and never sees a session or step-up token; adapters own HTTP, CSRF,
// response validation and the session, and reject with an ApiError.
//
// A factor's begin receives the password the operator typed to claim the
// install, so the adapter can trade it for a step-up grant without asking
// again. The wizard keeps it in memory only until a factor is saved or the
// operator skips, and never stores it.
import type { ReactNode } from 'react';
import type { SetupCompleteRequest, SetupStatus } from '../firstrun.js';
import type { HostShell } from '../hoststep.js';
import type { ReadinessCapability, ReadinessPanelCopy } from '../readiness-panel/adapter.js';

export type { ReadinessCapability };

/**
 * What a successful claim left behind. `signed-in`: the browser holds the new
 * administrator's session, so the steps after the claim can run. `claimed`:
 * the account exists but no session could be established; the wizard ends and
 * the product sends the operator to sign in.
 */
export type SetupClaimOutcome = 'signed-in' | 'claimed';

/** An authenticator-app enrolment, begun for the signed-in administrator. */
export interface TotpEnrolment {
  /** Base32 secret, for typing into the app by hand. */
  secret: string;
  /** The otpauth:// URI the QR code encodes. */
  uri: string;
}

export interface TotpCapability {
  begin(password: string, signal: AbortSignal): Promise<TotpEnrolment>;
  /** Resolves once the first code verified and the factor is saved. */
  confirm(code: string, signal: AbortSignal): Promise<void>;
  /** The product's QR rendering of `uri`; without it only the secret shows. */
  renderQr?(uri: string): ReactNode;
}

export interface PasskeyCapability {
  begin(password: string, signal: AbortSignal): Promise<PublicKeyCredentialCreationOptionsJSON>;
  /** Resolves once the credential is verified and saved. */
  finish(credential: RegistrationResponseJSON, signal: AbortSignal): Promise<void>;
}

/** A product's own step, after the shared ones. */
export interface ProductStep {
  id: string;
  /** The step's heading and its name in the progress list. */
  title: string;
  /** The step's body. It calls `next` when its own work is saved. */
  render(next: () => void): ReactNode;
}

export interface SetupCopy {
  /** Accessible name of the progress list. */
  progress: string;
  /** "Step 2 of 5", announced beside each heading. */
  stepOf(step: number, total: number): string;
  loading: string;
  continue: string;
  back: string;
  retry: string;
  /** Heading of a failed status request, the 503 setup-code-unavailable state included. */
  statusErrorTitle: string;
  /** A rate-limited request; `seconds` is the server's Retry-After, when sent. */
  rateLimited(seconds: number | undefined): string;
  account: {
    title: string;
    intro: string;
    code: string;
    /** Introduces the host command that reads the code, per shell. */
    codeStep: Record<HostShell, string>;
    /** Copies the host command. */
    copy: string;
    /** The command is on the clipboard. */
    copied: string;
    /** The link carried the code, so there is no field. */
    codeFromLink: string;
    /** When the outstanding code stops working. */
    expires(at: Date): string;
    username: string;
    password: string;
    passwordHint: string;
    /** A required field left empty. */
    required: string;
  };
  updates: {
    title: string;
    /** The question: "Automatic updates". */
    label: string;
    on: string;
    onDescription: string;
    off: string;
    offDescription: string;
    /** Claims the install: "Create account". */
    submit: string;
  };
  secure: {
    title: string;
    intro: string;
    totp: string;
    passkey: string;
    skip: string;
    totpSecret: string;
    totpCode: string;
    totpConfirm: string;
    totpDone: string;
    passkeyDone: string;
    /** Under passkeyDone: "This passkey can also reset your password if you forget it." */
    passkeyRecovers: string;
    /** The product offers passkeys but this browser cannot create one. */
    passkeyUnsupported: string;
    /** The browser ceremony ended without a credential (cancelled or timed out). */
    passkeyCancelled: string;
    /** The page's address is not the product's passkey host name, for example an IP address. Name the product's public address setting, or localhost. */
    passkeyNeedsHostName: string;
  };
  /** The readiness step; the panel's loading, retry and rate-limit copy come from above. */
  readiness: Omit<ReadinessPanelCopy, 'loading' | 'retry' | 'rateLimited'> & {
    title: string;
    intro: string;
    /** Continuing with items open; they stay in Settings. */
    pending: string;
  };
}

export interface SetupTestIds {
  wizard: string;
  progress: string;
  loading: string;
  statusError: string;
  retry: string;
  stepHeading: string;
  codeInput: string;
  codeStep: string;
  codeStepCopy: string;
  usernameInput: string;
  passwordInput: string;
  accountContinue: string;
  updatesOn: string;
  updatesOff: string;
  updatesBack: string;
  updatesSubmit: string;
  stepError: string;
  totpStart: string;
  passkeyStart: string;
  secureSkip: string;
  totpSecret: string;
  totpCodeInput: string;
  totpConfirm: string;
  secureContinue: string;
  /** Every readiness row; the row also carries `data-item-id` and `data-state`. */
  readinessItem: string;
  readinessApprove: string;
  readinessPassword: string;
  readinessApproveSubmit: string;
  readinessRecheck: string;
  readinessContinue: string;
  productStep: string;
}

export interface SetupAdapter {
  /** GET setup/status, validated with isSetupStatus. Rejects with an ApiError (503 `unavailable` included). */
  status(signal: AbortSignal): Promise<SetupStatus>;
  /** POST setup/complete. Never retried: the code is single use. */
  complete(request: SetupCompleteRequest, signal: AbortSignal): Promise<SetupClaimOutcome>;
  /** Omitted while the product has no enrolment API; the step skips when neither factor is offered. */
  totp?: TotpCapability;
  passkey?: PasskeyCapability;
  /** Omitted when the product reports no host readiness. */
  readiness?: ReadinessCapability;
  productSteps?: readonly ProductStep[];
  /** Setup was already done (status answered needsSetup: false). */
  onAlreadySetUp(): void;
  /** The last step finished, or the claim left no session. */
  onComplete(outcome: SetupClaimOutcome): void;
  copy: SetupCopy;
  testIds: SetupTestIds;
}
