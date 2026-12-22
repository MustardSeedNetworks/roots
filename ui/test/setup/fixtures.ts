// Test copy, test IDs and one readiness report per state. Not shipped: each
// product supplies its own copy and IDs through the adapter.
import { vi } from 'vitest';
import type { ApiError } from '../../src/errors.js';
import type { SetupStatus } from '../../src/firstrun.js';
import type { ReadinessReport } from '../../src/readiness.js';
import type { SetupAdapter, SetupCopy, SetupTestIds } from '../../src/setup/adapter.js';

export const copy: SetupCopy = {
  progress: 'Setup progress',
  stepOf: (step, total) => `Step ${String(step)} of ${String(total)}`,
  loading: 'Loading',
  continue: 'Continue',
  back: 'Back',
  retry: 'Retry',
  statusErrorTitle: 'Setup cannot start',
  rateLimited: (seconds) =>
    seconds === undefined ? 'Too many attempts.' : `Too many attempts. Wait ${String(seconds)}s.`,
  account: {
    title: 'Account',
    intro: 'Create the administrator.',
    code: 'Setup code',
    codeStep: {
      posix: 'In a terminal on the host:',
      'powershell-admin': 'In PowerShell as administrator:',
    },
    copy: 'Copy',
    copied: 'Copied',
    codeFromLink: 'The setup code came with your link.',
    expires: (at) => `Code expires ${at.toISOString()}`,
    username: 'Username',
    password: 'Password',
    passwordHint: 'Let your password manager suggest one.',
    required: 'Required',
  },
  updates: {
    title: 'Updates',
    label: 'Automatic updates',
    on: 'On (recommended)',
    onDescription: 'Checks for new releases.',
    off: 'Off (air-gapped)',
    offDescription: 'Never connects out.',
    submit: 'Create account',
  },
  secure: {
    title: 'Secure your account',
    intro: 'Add a second factor.',
    totp: 'Authenticator app',
    passkey: 'Passkey',
    skip: 'Skip',
    totpSecret: 'Or type this key:',
    totpCode: 'Code from the app',
    totpConfirm: 'Verify',
    totpDone: 'Authenticator added.',
    passkeyDone: 'Passkey added.',
    passkeyRecovers: 'This passkey can also reset your password if you forget it.',
    passkeyUnsupported: 'This browser cannot create passkeys.',
    passkeyCancelled: 'The passkey prompt closed without a passkey.',
    passkeyNeedsHostName:
      'Passkeys need a host name. Open the product at its public address or localhost.',
  },
  readiness: {
    title: 'Host readiness',
    intro: 'What the host still needs.',
    allReady: 'The host is ready.',
    pending: 'Open items stay in Settings.',
    state: {
      ready: 'Ready',
      missing: 'Missing',
      approve: 'Needs approval',
      consent: 'Needs consent',
    },
    installer: 'Installer:',
    approve: 'Approve',
    approvePassword: 'Your password',
    approveSubmit: 'Confirm',
    consentOn: (os) => `On ${os}:`,
    openSettings: 'Open Settings',
    recheck: 'Check again',
  },
};

/** Each test ID is its own key, so a query names the field it finds. */
export const ids: SetupTestIds = {
  wizard: 'wizard',
  progress: 'progress',
  loading: 'loading',
  statusError: 'statusError',
  retry: 'retry',
  stepHeading: 'stepHeading',
  codeInput: 'codeInput',
  codeStep: 'codeStep',
  codeStepCopy: 'codeStepCopy',
  usernameInput: 'usernameInput',
  passwordInput: 'passwordInput',
  accountContinue: 'accountContinue',
  updatesOn: 'updatesOn',
  updatesOff: 'updatesOff',
  updatesBack: 'updatesBack',
  updatesSubmit: 'updatesSubmit',
  stepError: 'stepError',
  totpStart: 'totpStart',
  passkeyStart: 'passkeyStart',
  secureSkip: 'secureSkip',
  totpSecret: 'totpSecret',
  totpCodeInput: 'totpCodeInput',
  totpConfirm: 'totpConfirm',
  secureContinue: 'secureContinue',
  readinessItem: 'readinessItem',
  readinessApprove: 'readinessApprove',
  readinessPassword: 'readinessPassword',
  readinessApproveSubmit: 'readinessApproveSubmit',
  readinessRecheck: 'readinessRecheck',
  readinessContinue: 'readinessContinue',
  productStep: 'productStep',
};

export const pending: SetupStatus = {
  needsSetup: true,
  defaultUsername: 'admin',
  setupCodeStep: {
    file: '/var/lib/p/setup/code',
    command: 'sudo cat /var/lib/p/setup/code',
    shell: 'posix',
  },
  expiresAt: '2026-12-19T12:15:00Z',
  defaultUpdates: 'on',
};

export function apiError(fields: Partial<ApiError> & Pick<ApiError, 'code'>): ApiError {
  return { message: 'Something failed.', ...fields };
}

/** One report per readiness state, the visual fixtures for the readiness step. */
export const readinessFixtures = {
  ready: {
    ready: true,
    items: [{ id: 'capture', state: 'ready', title: 'Packet capture' }],
  },
  missing: {
    ready: false,
    items: [
      {
        id: 'npcap',
        state: 'missing',
        title: 'Npcap',
        detail: 'Capture needs the Npcap driver.',
        action: { installer: 'The installer offers Npcap; run it again and accept.' },
      },
    ],
  },
  approve: {
    ready: false,
    items: [
      {
        id: 'interface',
        state: 'approve',
        title: 'Interface eth1',
        action: { route: '/api/v1/interfaces/eth1/approve' },
      },
    ],
  },
  consent: {
    ready: false,
    items: [
      {
        id: 'location',
        state: 'consent',
        title: 'Location Services',
        action: {
          os: 'darwin',
          steps: ['Open Privacy & Security.', 'Turn on Location Services for the helper.'],
        },
      },
    ],
  },
  consentWithDeepLink: {
    ready: false,
    items: [
      {
        id: 'location',
        state: 'consent',
        title: 'Location Services',
        action: {
          os: 'darwin',
          steps: ['Turn on Location Services for the helper.'],
          deepLink:
            'x-apple.systempreferences:com.apple.preference.security?Privacy_LocationServices',
        },
      },
    ],
  },
} satisfies Record<string, ReadinessReport>;

export function makeAdapter(overrides: Partial<SetupAdapter> = {}): SetupAdapter {
  return {
    status: vi.fn(() => Promise.resolve(pending)),
    complete: vi.fn(() => Promise.resolve('signed-in' as const)),
    onAlreadySetUp: vi.fn(),
    onComplete: vi.fn(),
    copy,
    testIds: ids,
    ...overrides,
  };
}
