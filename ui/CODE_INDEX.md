# Authentication UI capabilities

## Browser passkeys

`src/webauthn.ts` owns native browser JSON conversion and authenticator calls.
Its exports are `supportsPasskeys`, `createPasskeyCredential` and
`getPasskeyCredential`. No HTTP or session policy belongs here.

## Error normalisation

`src/errors.ts` exports `ApiErrorCode`, `ApiError`, `toApiError`,
`apiErrorFromBody` and `responseToApiError`. It turns Connect errors, the shared
`pkg/apierr` body and the older seed and stem bodies into one `ApiError`. No
rendering or transport belongs here.

## Product boundary

`src/contracts.ts` defines `SignInAdapter`, `SignInOutcome` and `AuthFailure`.
Adapters validate wire responses, publish sessions and preserve failed saves.
No token-bearing result is part of the shared interface.

## First-run setup wizard

`src/setup/SetupWizard.tsx` orchestrates the steps over `SetupAdapter`
(`src/setup/adapter.ts`): transport, optional TOTP/passkey/readiness
capabilities, product steps, copy and test IDs. Each step is its own component
(`AccountStep`, `UpdatesStep`, `SecureStep`, `ReadinessStep`). No HTTP, CSRF,
token or product copy belongs here.

## Host readiness panel

`src/readiness-panel/ReadinessPanel.tsx` renders a readiness report over
`ReadinessCapability` (`src/readiness-panel/adapter.ts`); the wizard's
`ReadinessStep` and product Settings both mount it. The report types and
validators stay React-free in `src/readiness.ts`.

## Passkey recovery

`src/recovery/PasskeyRecovery.tsx` is the "Forgot password" page over
`PasskeyRecoveryAdapter` (`src/recovery/adapter.ts`): begin, the WebAuthn get
(`src/webauthn.ts`), finish to a grant, the new password, complete. It reuses
the wizard's `errorText` and `useUnmountSignal`.

## Account security

`src/account/AccountSecurity.tsx` is the signed-in security page over
`AccountAdapter` (`src/account/adapter.ts`): password change, optional passkeys
and authenticator-app capabilities, and sign-out. Each factor change takes the
current password for the product's step-up.

## Package verification

`scripts/test-package.ts` installs the actual packed artifact into an isolated
consumer, checks its license, compiles against its types and imports its runtime.
`scripts/prepare-package.ts` includes the repository license unchanged.

## Release verification

`scripts/release-policy.ts` validates stable UI release tags against package
identity and version, and requires the package to stay private with no registry
configuration. `attach-auth-ui.yml` attests the tarball retained by the isolated
consumer check and attaches it to the `auth-ui-v*` GitHub release.
