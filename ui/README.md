# Shared authentication interface

This source-available package ships as a tarball attached to each
`auth-ui-vX.Y.Z` GitHub release. It is never published to a registry. Its
independent package version is not the Roots Go module version.

## Boundary

The shared interface receives semantic outcomes, never access or refresh tokens.
Of a session it holds only the CSRF token, in memory (`./session`).
Product adapters own validated HTTP responses, secure cookies, their routes,
authorization and publication of the authenticated session. An authenticated
outcome is permitted only after required credential state is durably saved.
TOTP challenges remain in memory and are not successful sign-ins.

Passkey sign-in uses discoverable credentials through the standard browser JSON
API. A cancelled or timed-out browser ceremony is not a server authentication
failure; browsers may report both as `NotAllowedError`. Do not infer which one
occurred from that exception alone. Unsupported browsers require the password
path; do not substitute incomplete credential serialization. A browser refuses
the ceremony with `SecurityError` when the page's address is an IP address or a
host name other than the server's relying party (`isWrongPasskeyHost`); each
screen then shows the product's copy, which says a passkey needs a host name
and names the product's public address setting or localhost.

The interface describes the shared target, not current product readiness:

- Seed must replace its username-dependent passkey ceremony and complete its
  fail-closed persistence fix before implementing this adapter.
- Stem must integrate restart-safe credential storage before claiming readiness.
- NIAC must implement human sessions and authentication endpoints first.

The first-run setup wizard (`./setup`), the passkey recovery page
(`./recovery`), sign-in with file-trigger recovery and the auth gate
(`./signin`) and the account-security page (`./account`) ship, below.
Their server-enforced ownership and recent-authentication boundaries must exist
before replacing the corresponding product flows. Existing TOTP stays supported.
Sharing this package does not share accounts or introduce cross-product SSO.

## Errors

`@mustardseednetworks/auth-ui/errors` turns any failure into one `ApiError`
(`code`, `message`, `hint`, `field`, `requestId`, `retryAfter`, `status`) so a
screen can say what happened and the next step. Use `responseToApiError` for a
non-OK `fetch` response, `apiErrorFromBody` when the body is already parsed, and
`toApiError` for a thrown value (Connect error, network failure, abort). A
non-OK response is never reported as `network`; that code means no response at all.
When the server names the message by code, `text` holds that code and its values, so
a product can word it in the page's language; for a code it does not know it shows
`message`.
The few messages the package words itself, such as the one for no response, are in
English or Spanish by the page's `<html lang>`.

## Session refresh

`@mustardseednetworks/auth-ui/refresh` keeps a page signed in when its access
token lapses. `createSessionRefresh({ onSessionChanged })` returns one function
per page: hand it a request, and when that is refused with 401 it refreshes the
session once and sends the request again. Requests refused together share the
refresh. A second refusal means the session is over, which the product shows.

Each refresh token works once, so the helper guards the two ways a good session
used to end. The refresh is sent `keepalive`, so a reload cannot lose the answer
that carries the next token; never give it a signal that aborts with the page.
And a refused refresh still sends the request once more, because another tab may
have refreshed first and left a live session in the shared cookies.

Send every request that needs a session through the same function, the check on
page load included: by then the access cookie may have expired with only the
refresh cookie left. It also knows which refusals are late. A request refused
after a refresh it was sent before is sent again without a second refresh.

A refresh can also leave the question open: the daemon answered 429 or 5xx, or
409 because another tab had just redeemed the token, or did not answer. The session may still be good, so the helper never hands the
request's 401 back then. It throws `SessionUndecidedError`, an `ApiError` with
what the daemon said: show it like any failure, and do not sign out. So a 401
that does come back means the session is over, for every request alike. Show
sign-in then, but do not send a sign-out to get rid of the cookies: it could end
the session another tab was just given. The daemon leaves the dead cookies in
place for the same reason, so a cookie alone is no sign of a session (`Renewable`
in roots' `pkg/session`).

`onSessionChanged` runs after every refresh,
before anything is sent again, with its result: `refreshed` and the daemon's
answer, `refused`, or `undecided`. Drop the token kept for the old session
there. A transport that throws its refusals (Connect) passes a second argument
that recognises one, as does a session check that answers 200 and says
"anonymous" in its body.

## Session requests

`@mustardseednetworks/auth-ui/session` adds the CSRF token to that refresh.
`createSession({ readToken, onSessionOver })` returns one object per page. Tell
it when the page signs in (`begin`), goes on in a new session after a password
change (`renewed`) and signs out (`end`), and hand every request that needs the
session to `send`:

```ts
const response = await session.send(
  (csrfToken) => fetch(url, { method: 'POST', headers: { [CSRF_HEADER]: csrfToken }, body }),
  { write: true },
);
```

- The token is read once and shared. A refresh, a sign-in or another tab's
  refresh replaces it, and an answer from before the change is not kept.
- A write refused for its token is sent once more with the current one. Any
  other refusal, a timeout or a lost connection is never sent again.
- `onSessionOver` runs when a request of the current session is still refused
  after the refresh: once, and only for a page that was signed in. A request
  from an earlier session cannot end the new one, nor act in it.
- A `quiet` request, such as a crash report, never ends the session.
- Await `beforeSignIn()` before every request that brings a new session: a
  sign-in, a password change. It waits up to 3 seconds for a refresh still under
  way, which cannot be called back: the browser finishes a keepalive request the
  page has aborted and stores its cookies, which would replace the new session's.
  No other refresh starts until the function it returns is called, for at most 20
  seconds. Call that in a `finally`, after `begin` or `renewed`. A password change
  that goes through `send` itself passes `replacesSession`.

A daemon that sends the token with the refresh answer passes `tokenFrom`. URLs,
error classes, timeouts, step-up and sign-out stay in the product. The daemon's
refusal has to name the header in `field`, as roots' `apierr.ErrorFunc` does.

## Step-up

`@mustardseednetworks/auth-ui/stepup` is the browser half of roots'
`pkg/stepup`: `isStepUpGrant` validates the step-up response before its token is
used, `isStepUpRequired(error, header)` recognises a guarded request refused for
want of a fresh step-up (ask for the password), and `isStepUpPasswordWrong`
recognises a wrong password at the prompt, a 403 on `password` that must never
end the session. Neither the step-up nor the guarded request may be retried.
The password field itself stays in each product, in its own form components.

## Restart

`@mustardseednetworks/auth-ui/restart` is the browser half of a restart the
operator asked for (roots `pkg/reexec`). The product's restart request
answers with the daemon's `startedAt`; `waitForRestart` polls the public
`/__version` through the product's own fetch, each probe with its own deadline,
until `startedAt` differs, and resolves with the new value. A refused connection
or error status mid-restart is retried, never shown. Every session ends with the
restart, so the product then sends the operator to sign in.

`@mustardseednetworks/auth-ui/restart-progress` exports `RestartProgress`, the
screen a product shows for that wait: `{ since, probe, onBack, copy }`. It says
the daemon is restarting, calls `onBack` when `waitForRestart` resolves, and
after two minutes says what to check (`copy.slowMessage`, `copy.slowHint`) with
a Keep waiting button that starts the wait again. Its test ids are fixed:
`restart-progress`, `restart-progress-status`, `restart-progress-slow` and
`restart-progress-keep-waiting`. It needs the optional peers `react` and
`@mustardseednetworks/ui-shared`.

## Host steps

`@mustardseednetworks/auth-ui/hoststep` is the shape of the two steps that stay
on the host by design: reading the 0600 setup code (or a recovery token) and
creating the recovery trigger file. The server builds it with roots
`securedir.ReadStep` / `CreateStep`, so the setup and recovery pages show the
file, the exact command for the daemon's platform (`sudo cat`, `sudo -u
<account> touch`, administrator PowerShell `Get-Content` / `New-Item`) and
where to run it (`shell`). `isHostStep` validates it. The page copy stays in the
product.

## First-run setup and recovery

`@mustardseednetworks/auth-ui/firstrun` is the wire contract every product
serves: `SetupStatus` (`GET /api/v1/setup/status`), `SetupCompleteRequest`
(`POST /api/v1/setup/complete`: `code`, `username`, `password`),
`RecoveryStatus` (`GET /api/v1/recovery/status`) and `RecoveryCompleteRequest`
(`POST /api/v1/recovery/complete`: `token`, `password`). They mirror roots
`setupcode.Status` / `CompleteRequest` and `recovery.Status` /
`CompleteRequest`; `isSetupStatus` and `isRecoveryStatus` validate a response.
Passkey recovery ("Forgot password" for an account with a passkey) adds
`PasskeyRecoveryGrant` (`POST /api/v1/recovery/passkey/finish`: `grant`,
`expiresAt`, checked by `isPasskeyRecoveryGrant`) and
`PasskeyRecoveryCompleteRequest` (`POST /api/v1/recovery/passkey/complete`:
`grant`, `password`), mirroring roots `recovery.PasskeyGrant` /
`PasskeyCompleteRequest`.

An installer opens or prints the first-run link roots `setupcode.Link` builds,
`https://<host>:<port>/setup#code=<code>`. The code rides in the fragment, so
it never reaches a server log or a `Referer`. The setup page calls
`takeSetupCode(window.location, window.history)` once on load: it returns the
code and clears it from the address bar and history.

## Why an update failed

`@mustardseednetworks/auth-ui/update-reason` words the `texts` of a failed update or check
(roots `update.Status` and `update.Availability`) in the page's language, English or Spanish.
A test holds its sentences against `update.TextCodes()`.

```ts
const reason = updateReason(attempt, { name: 'Widget', command: 'widget' });
```

`reason.sentences` go below the product's own line about the outcome. `reason.detail` is what
no sentence covers, such as the system's own message, as untranslated plain text: show it
last, under `reason.detailLabel`. Without a reason, because the failure has no code or one of
a later version, show `attempt.error`, which has everything.

Paths, processes and the detail are for whoever may install updates. A server sends everybody
else `Status.WithoutDetails()` and `Availability.WithoutDetails()`.

## Host readiness

`@mustardseednetworks/auth-ui/readiness` mirrors roots `readiness.Report`: one
item per thing the host still needs, `{id, state, title, detail, action}` with
`state` one of `ready`, `missing` (the action names what the installer should
have done), `approve` (the product's step-up-guarded REST `route` or Connect
`procedure`, `/pkg.Service/Method`: exactly one) or
`consent` (the host OS's `steps`, plus a `deepLink` into its settings only when
the browser runs on the daemon's host). `isReadinessReport` validates a
response, each action against its state. Items and copy are product policy.

`@mustardseednetworks/auth-ui/readiness-panel` exports `ReadinessPanel`, the
one rendering of a report: the setup wizard's readiness step and a product's
Settings both mount it. It takes a `ReadinessCapability` (`load`, and `approve`
which performs the product's step-up and the call), `ReadinessPanelCopy` and
`ReadinessPanelTestIds`, and needs the same optional peers as the wizard. It
loads on mount, shows a failed load with Retry, and keeps the report on screen
while it reloads. `approve` items ask for the password and call `approve` with
the item's target (`{ route }` or `{ procedure }`); a wrong password stays on
the field and nothing is retried. `consent` items list the host OS's steps, the
settings deep link when the report carries one, and a re-check. The pure
`readiness` entry stays free of React.

## Setup wizard

`@mustardseednetworks/auth-ui/setup` exports `SetupWizard`, the one first-run
flow every product mounts at `/setup`, and its `SetupAdapter` contract. It needs
the optional peers `react`, `react-dom`, `lucide-react` and
`@mustardseednetworks/ui-shared` (the products already carry all four).

Steps, in order:

1. **Account**: the setup code (from the first-run link, otherwise a field
   beside the host command `setupCodeStep` names), the username
   (`defaultUsername`) and a password field marked `new-password`, so the
   browser's password manager offers one. The server never suggests a password.
2. **Updates**: "On (recommended)" or "Off (air-gapped)", preselected from
   `defaultUpdates` (On without it). Its submit posts `setup/complete` with
   `updates`, so the claim and the choice land together and the callout gate
   never opens before the operator chose. A refused code, username or password
   returns to the Account step with the message on that field; a refused code
   also re-reads setup status, so the expiry shown is current. The host command
   wraps and has a Copy button.
3. **Secure your account** (signed in): an authenticator app or a passkey, or
   Skip. A passkey added here also says it can reset the password
   (`secure.passkeyRecovers`). Shown only when the adapter offers `totp`, or `passkey` and the browser
   supports passkeys. A cancelled or timed-out ceremony, an unsupported browser
   and a server failure each say so. Each factor's `begin(password, signal)`
   receives the password the operator typed to claim the install, the same
   shape as `./account`, so the adapter can trade it for a step-up grant
   without asking again. The wizard holds it in component state only, never in
   storage, the URL or a log, and drops it once a factor is saved, on Skip and
   on unmount; a failed begin, a wrong code or a cancelled ceremony keeps it for
   the retry. A claim that leaves no session keeps nothing.
4. **Host readiness** (when the adapter offers `readiness`): the product's
   report in `ReadinessPanel` (see Host readiness), then Continue, whether or
   not items are still open.
5. **Product steps**: `productSteps`, each a title and a body that calls `next`.

A failed `setup/status` (the 503 `setupcode.Unavailable` included) shows the
error's message and hint with Retry, which requests the status again. A claimed
install calls `onAlreadySetUp`; the last step, or a claim that returned
`claimed` without a session, calls `onComplete`.

Every string and every test ID comes from the adapter; the package ships no
product copy. Pass the link's code as the `code` prop, read once with
`takeSetupCode` where the setup route is entered (not in render: it clears the
fragment). Status is read once per mount and on Retry, never after the claim,
so an adapter rebuilt when the new session appears does not end the wizard. Keep
`/setup` mounted until `onComplete`: a route guard on "signed in and set up"
would unmount it after the claim.

roots has no Storybook, so the readiness step's visual fixtures are one report
per state in `test/setup/fixtures.ts` (ready, missing, approve, consent, consent
with a deep link), each rendered and checked with axe in
`test/setup/ReadinessStep.test.tsx` and `test/readiness-panel/ReadinessPanel.test.tsx`.

## Passkey recovery

`@mustardseednetworks/auth-ui/recovery` exports `PasskeyRecovery`, the
"Forgot password" page for an account with a passkey, and its
`PasskeyRecoveryAdapter`. The product mounts it from the sign-in page's
"Forgot password" link and serves the three routes (roots `pkg/recovery`).
The flow: the passkey prompt (`begin`, a discoverable WebAuthn get, `finish` to
a five-minute grant), then the new password (`complete`), then back to sign-in
with `onSignIn`. The grant stays in component state; nothing is stored.

The page relies on these answers: `finish` refuses a passkey no account holds
with 401; `complete` refuses a spent or expired grant with 401 and a password
the policy rejects with 400 and field `password` (which keeps the grant). A
grant past its `expiresAt` restarts the flow without a request. A cancelled
prompt, a browser with no passkey for the site, an unsupported browser and an
unknown passkey each show their own copy, which should name the fallback: ask
an administrator, or use the recovery file on the host.

## Sign-in and the auth gate

`@mustardseednetworks/auth-ui/signin` exports three screens, each with an
adapter (transport, copy and test IDs, as in `./setup`):

- `AuthGate` probes setup and session state (`probe`: `setup`, `signed-out` or
  `signed-in`). It renders the product's setup, one signed-out screen
  (`sign-in`, `file-recovery` or `passkey-recovery`, switched with
  `navigation.show`) or the app. Inside the app, `useAuthGate().recheck()`
  probes again after a sign-out or a 401. A failed probe shows why, with a
  retry: `copy.unreachable` when nothing answered, `copy.rateLimited` for too
  many attempts, and otherwise what the server said. Pass a stable adapter: a new
  one re-probes.
- `SignIn`: username and password, then the authenticator-app code when
  `password` resolves `totp-required` with the server's MFA token, plus a
  passkey button when the adapter has `passkey` and the browser supports it.
  Wrong credentials (401) show one sentence for both fields; `rate_limited`
  shows the Retry-After. A wrong code is a 401 on field `code`, and any other
  401 on the code step means the challenge expired, so the form returns to the
  password step. `notice` explains why the operator is here; `extras` holds
  product-owned controls such as SSO buttons and the certificate trust link.
- `FileRecovery`: shows the trigger command until a token is outstanding,
  polling `status` every `RECOVERY_POLL_MS`, then the token command, its
  expiry, and the token and new-password form. `complete` is never retried; a
  refusal on field `token` or `password` shows on that field.

## Account security

`@mustardseednetworks/auth-ui/account` exports `AccountSecurity`, the signed-in
operator's security page, over `AccountAdapter`. It covers:

- **Password change.** Needs the current password. A policy refusal is a 400
  on field `newPassword`.
- **Passkeys** (optional `passkeys` capability): list, add with a name, rename,
  and remove.
- **Authenticator app** (optional `totp` capability): set it up (secret, the
  product's QR code, then the first code), or remove it with the password and a
  current code.
- **Sign-out.**

A product with API tokens gives the optional `apiTokens` capability. A new
password does not end them, so the password form then says how many stay active
and offers to revoke them all, unticked. `changePassword` gets
`revokeApiTokens: true` when the operator ticked it, and the server revokes them
in that request.

`embedded` leaves the heading and frame to the product, for a page whose
sections have their own. An account single sign-on created gets no
`AccountSecurity` at all: a factor kept here would outlive the provider's
decision to cut the person off, so the product says who manages its sign-in.

Every change that adds, removes or replaces a factor takes the current
password. The adapter trades it for the product's step-up grant before the
guarded request, so the server enforces recent authentication; a wrong
password is `permission_denied` on field `password`. A change is shown as saved
only after the server accepted it, and the lists are re-read from the server.
Recovery codes are not part of design B: recovery is the host file trigger and,
with a passkey, `./recovery`.

The screen's shape relies on these server rules. Every product must
implement them the same way:

- **Registration is bound to its begin.** Passkey `finish` and TOTP `confirm`
  carry no password. The server binds each to the single-use, short-lived
  ceremony that the step-up-gated `begin` created, for the same account and
  session, and refuses a `finish` or `confirm` that has no matching `begin`.
- **Rename and remove go by id, scoped to the signed-in account.** Another
  account's id is a 404, not a 403.
- **Passkey sign-in requires user verification.** It requests
  `userVerification: "required"`, which is why a passkey sign-in satisfies the
  TOTP requirement.
- **The password always remains a way in.** Removing the last passkey is
  allowed.

## Validation

Use the repository's pinned Node/npm versions, then run from this directory:

```sh
npm ci
npm run lint
npm run typecheck
npm test
npm run test:package
npm audit
```

The package test installs a tarball into a separate temporary consumer and
checks exported types and runtime imports. It is not product adoption or browser
acceptance.

## Installing in a product

Depend on the release asset by exact URL. Never use a local-file dependency, and
never use a git dependency on this repository:

```sh
npm install --save-exact \
  https://github.com/MustardSeedNetworks/roots/releases/download/auth-ui-v<version>/mustardseednetworks-auth-ui-<version>.tgz
```

The lockfile records the tarball's integrity, so a changed asset fails the
install. To check provenance before adopting a version:

```sh
gh attestation verify mustardseednetworks-auth-ui-<version>.tgz --repo MustardSeedNetworks/roots
```

npm's seven-day `min-release-age` applies to registry resolution, so it does not
delay this URL dependency, and no exception to the guard is needed. Bumping is
a URL edit; a product that wants Renovate to propose it adds a regex manager
over the URL with the `github-releases` datasource (`extractVersion`
`^auth-ui-v(?<version>.+)$`).

## Releases

Release-please versions `ui` independently and creates `auth-ui-vX.Y.Z` tags.
Roots' Go releases retain `vX.Y.Z` tags and exclude UI-only changes. Both
components remain in the existing combined release pull request.

When an `auth-ui-v*` release is published, `attach-auth-ui.yml` checks out the
tag, verifies it is on `main`, validates the metadata (`scripts/release-policy.ts`
requires `private: true` and no `publishConfig`), runs lint, typecheck, coverage
and audit, then attests and attaches the exact tarball the isolated consumer
check accepted (`AUTH_UI_ARTIFACT_PATH` tells `npm run test:package` where to
copy it). It never replaces an existing asset: consumers pin its integrity, so a
rerun on an attached release fails closed. To attach to a release published
before this workflow existed, run it with `workflow_dispatch` and the tag.

References: [release-please manifests](https://github.com/googleapis/release-please/blob/main/docs/manifest-releaser.md)
and [artifact attestations](https://docs.github.com/actions/security-for-github-actions/using-artifact-attestations).
