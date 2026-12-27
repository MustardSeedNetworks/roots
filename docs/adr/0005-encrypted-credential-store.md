# ADR 0005 — One encrypted credential store for single-account products

**Status:** Accepted (amended 2026-12-08: session second-factor step and local credential)
**Date:** 2026-11-28

## Context

The owner approved "design B" for fleet authentication on 2026-11-27: no
default credential anywhere, first run proved by a one-time setup code in a
0600 file, and one shared mechanism in foundation with policy left in each
product. Stem and trellis stay single-admin; niac gets a human login later.
Seed keeps its multi-user SQLite model and adopts only the shared pieces.

The first thing design B has to fix is a HIGH defect in stem: the TOTP secret,
the passkeys and the passkey user handle live in `Manager` memory, so any
restart or upgrade silently drops an operator to password-only. Stem's
`credentials.json` holds only a username and a password hash. An unwired
`internal/authstate` package (stem #1394, #1402) and a niac twin hold a
durable record schema but no loader, no encryption and no Windows trust
decision, and foundation has no protected-file reader (plan row AUTH-STEM).

Two existing ADRs constrain the answer. Seed ADR-0015 requires an at-rest key
that is separate from the JWT secret. Stem ADR 0006 keeps the licence file
keyed to the device fingerprint and says that any secret that must survive a
hardware change gets its own CSPRNG key and amends that ADR. A TOTP secret is
exactly that secret.

## Decision

`pkg/credstore` persists the one account of a product in one sealed file.

### The record

One account per store. That fits stem, trellis and niac, and keeps illegal
states out of the type. Seed's many users stay in its database, and its TOTP
and passkey tables are untouched by this ADR.

| Field | Notes |
| --- | --- |
| `Username` | Chosen at setup. |
| `PasswordHash` | PHC string from `pkg/password`. The store treats it as opaque text; the password package owns its validation. |
| `UserHandle` | 32 random bytes, generated once by the store and immutable. WebAuthn needs the same handle after a restart or the stored passkeys can never match an assertion. |
| `TOTPSecret` | Base32 secret, empty when not enrolled. Only a verified enrolment is stored; a staged secret stays in the product's memory, so an abandoned enrolment leaves nothing behind. No separate "enabled" flag exists, so "secret set but not enabled" cannot be represented. |
| `Passkeys` | Name, creation time and the complete `webauthn.Credential`, encoded with `passkey.MarshalCredential`. A sign-in updates the counter, so each passkey login is a store write. |
| `Epoch` | Starts at 1. The store increments it when the password hash changes and on recovery. Products compare it to invalidate sessions in the session slice. The store alone manages it and the `UserHandle`; an `Update` callback cannot change either. |

The record is JSON inside the ciphertext, decoded strictly (unknown fields
refused, trailing data refused) and bounded at 1 MiB, the same budget as the
passkey ceremony input. A schema number inside the record lets a future change
migrate deliberately.

**Lockout state is not in the record.** Failed-login counters change on every
bad guess, so persisting them means an encrypted write per attempt, and a
write that fails under attack must either fail the login or ignore the
counter. Memory-only counters reset on restart, which gives an attacker five
more guesses per restart. A restart needs local control of the machine, which
is a stronger capability than guessing passwords. The limiter slice owns this
and may persist a coarse "locked until" timestamp separately if the owner
wants it. It does not belong with the secrets.

### API

```go
func Open(dir string, opts Options) (*Store, error)
func (s *Store) Account() (Account, error)               // deep copy; ErrUnclaimed when no account
func (s *Store) Update(fn func(*Account) error) error    // the one mutation path
func (s *Store) ClearSecondFactors() error               // recovery
func (s *Store) RotateKey() error
func ProcessTrust() (securedir.Options, error)           // Windows run-mode trust
```

`Update` hands the callback a deep copy (the zero `Account` when unclaimed),
validates the result, seals and writes it, and only then replaces the in-memory
copy. A failed write leaves memory as it was, and the store then reloads from
disk, because a rename may have happened even though the call failed. If the
reload fails too, the store refuses every call, and a product must stop
authenticating, not fall back to stale state. *Amended 2026-12-26:* it no longer
needs a restart to come back; see "A store that broke". Callers get
read-modify-write atomicity from the store's mutex. One process owns a
directory at a time by `pkg/instance`.

Setup is `Update` on an unclaimed store. Recovery is one `Update` that sets the
new hash and clears `TOTPSecret` and `Passkeys` in a single write, so a crash
cannot leave a recovered password with the old second factors.
`ClearSecondFactors` is that clearing without a password change, for the
operator who has lost their authenticator.

### Encryption at rest

The file is sealed with AES-256-GCM under its own data-encryption key: 32 bytes
from `crypto/rand`, generated on the first write, stored in `credential.key`
beside the data. It is not derived from the device fingerprint, because a
hardware change must not destroy a TOTP secret, and not derived from the JWT
secret, per seed ADR-0015. Stem ADR 0006 is amended accordingly. Its licence
file stays device-keyed.

Layout of `credentials.sealed`: a format tag, a version byte, an 8-byte key ID,
a 12-byte random nonce, then ciphertext and tag. Everything before the nonce
is additional authenticated data, so a header edit fails authentication like a
body edit. A random nonce per write is safe at this write rate (the 2^32-message
bound for random GCM nonces is far away) and rotation resets it anyway.

**What the key beside the data does and does not do.** The two files share a
private directory, so anyone who can read one can read the other. The key
therefore does not stop root or the service account. It stops the cases that
actually leak: a copy of the data file in a backup, support bundle, snapshot or
log excerpt that was taken without the key, and a casual read of the file by
someone who finds it. It also turns tampering from silent into detected:
AEAD authentication fails on any modification. It does **not** prevent
rollback to an older valid file, since nothing outside the directory records
the current state; whoever can replace the file can already do worse. A
hardware-bound or operator-supplied key would strengthen the first case and
break air-gapped re-provisioning, and is rejected for the reason in ADR 0006.

**Rotation.** `RotateKey` is operator-initiated (a later CLI slice exposes it).
The key and the data are two files, so the order is crash-safe by construction:
the key file holds a `current` key and an optional `previous` key, each with its
ID, and the data header names the key that sealed it.

1. Write the key file with the new key as `current` and the old as `previous`.
2. Reseal the record under the new key.
3. Rewrite the key file without `previous`.

A crash after step 1 leaves data sealed under an ID the key file still knows.
A crash after step 2 leaves a harmless extra key. Opening finds the key by ID
and the next write reseals under `current`.

**Fail closed.** A sealed file with no key file, an unknown key ID, a failed
authentication, a malformed record or a file that is not a plain file is a
fatal error from `Open`. It never means "unclaimed": treating an unreadable
store as empty would hand the daemon to whoever reaches the setup page first
(the rule `newAuthManager` already states). An absent sealed file is
unclaimed, whether or not a key file exists, and nothing is written for an
unclaimed daemon.

### A store that broke

*Added 2026-12-26.* A store whose reload failed after a failed write reads its
files again on a later call, at most once a second. One caller reads, outside
the store's lock; the others get the last error at once. A read that never
returns keeps the store refused until the read returns or the service restarts.

A claimed store takes back only the account it held: the same `UserHandle`, at
the same `Epoch` or a later one. Files that are gone, or that belong to another
install or to an older password, leave it broken, and the error says what to do.
Opening the store after a restart has nothing to compare with and takes any
valid files, as before.

The limit: removing a passkey or TOTP does not move the epoch, so files from
before that removal are taken, and the removed factor is back, as it would be
after a restart with them. Closing that needs a counter that moves on every
write.

### Atomic writes and the directory

The store owns a dedicated directory (stem passes `<datadir>/auth`).
`Open` canonicalises it and calls `securedir.Ensure` for a missing directory or
`securedir.Verify` for an existing one. A shared data directory would make
`Verify` judge every unrelated file under it, so the store does not take one.
Every write goes through `securedir.WriteFile`: a temporary file with its
owner-only descriptor already in place, flushed, renamed over the target.
Reads use `securedir.OpenFile`, which refuses a symbolic link or reparse point.
The key file gets the same treatment, so on unix both are 0600 in a 0700
directory.

### Windows trust

`securedir` decides who may own and read the files from its trusted set (SYSTEM,
Administrators, TrustedInstaller) plus `Options.ExtraTrustedSIDs`. The product
runs in two modes with different identities:

- **Service** under LocalSystem, as stem's `dataDirOptions()` assumes today:
  no extras. The credential directory is judged exactly as the TLS private-key
  directory is, so the two cannot disagree.
- **Service under a virtual or service account**, and **foreground**
  (`stem serve` as a user): the process identity itself, as one extra SID.

`ProcessTrust` derives this from the process token, not from a flag: the token
user SID is SYSTEM, so the zero `Options`; any other SID, so
`ExtraTrustedSIDs: [that SID]`. It returns the zero value on unix, where
`securedir` already trusts root and the effective user. Products pass the
result as `Options.Trust`. Because the identity is read from the process, the
service and foreground modes cannot be configured out of step.
`ExcludeAdministrators` stays off. Administrators can already read the memory of
a service running as SYSTEM, so excluding them from the key would be a gesture
rather than a control.

Switching run mode against one directory (a service later started by hand as a
user, or the reverse) fails closed in `Verify` with `ErrUntrustedOwner` or
`ErrUnsafeAccess`. The remedy is recovery, which is a deliberate act, not an
automatic ACL rewrite.

### Migration of stem's `credentials.json`

**Require re-setup. Do not read the old file.** Pre-1.0 policy is no
compatibility shims, and the justification here is concrete: the old file holds
a username and a hash and nothing else, because the factors were never saved,
so there is nothing durable to carry over. A one-shot reader would be dead code
after one release, in the one component whose bugs matter most.

The cost is that an upgraded install comes up unclaimed and asks for setup. That
is acceptable because every stem release is deployed to the lab container
(CT307), where an operator re-runs setup. Unclaimed is also the safe failure:
nobody can log in, and claiming needs the setup code from the 0600 file.
Stem logs one event naming the stale file when it finds one and no sealed
store, and removes the file when the new store is first written, so a
superseded hash is not left on disk.

Environment-variable installs (`STEM_AUTH_USERNAME`/`STEM_AUTH_PASSWORD`) need a
decision too, because without a store file their factors would still vanish on
restart. Until the headless CLI replaces the variables, **the environment seeds
the store once**: when no sealed store exists and both variables are set, stem
hashes the password and writes it through `Update`; thereafter the store wins,
as the stored credential already does today. The factors then persist. The seed
is skipped while an old `credentials.json` exists: on the previous release that
file outranked the environment, so seeding from a stale environment would revert
a password set through setup. Such an install starts unclaimed, whether or not
the environment is set, and the operator either sets up through the web UI or
deletes the file to let the environment create the account.

### Recovery

Recovery by the root-only token file replaces the password and **clears TOTP and
passkeys** in the same write, and bumps `Epoch`. The user re-enrols. This is the
owner's decision of 2026-11-28: a recovery path that kept the second factors
would give whoever holds filesystem access the password but not the account,
and one that preserved them would make recovery useless to a user who lost the
authenticator.

### The environment-password path

Removing `STEM_AUTH_PASSWORD` and `TRELLIS_AUTH_PASSWORD` is part of design B and
needs `stem setup --generate-password` (as seed has) and a trellis equivalent.
That is **not** trivial in this slice: it needs the CLI command, the
single-instance lock so it cannot race a running daemon, and a decision on
printing the password once. It is a later slice, listed below. Slice 1 only
guarantees that the environment path no longer defeats persistence.

**Update 2026-11-30:** that later slice has landed. Stem and trellis no longer
read `STEM_AUTH_*` or `TRELLIS_AUTH_*`; an account is created only by the
one-time setup code or `<product> setup --generate-password|--password-stdin`.
The environment-seeding rule above described the interim release and no longer
applies.

### Sessions: the second-factor step and the local credential

*Amended 2026-12-08 (AUTHB-9, foundation#357).* `pkg/session` (slice 6) had
one way in, `Start` after a completed login, and one credential kind, the
browser access/refresh pair. Stem could not adopt it: its TOTP and passkey
login needs a step between a correct password and a session, and its command
line reads a bearer from the daemon descriptor that must outlive the fixed
15-minute `AccessTTL`. A product working around either would add a second
token-validation path beside `Authenticate`, and **`Authenticate` stays the
only check that admits a request.** Both additions live in the package:

- **Pending second factor.** `BeginSecondFactor` returns an opaque random
  token (stored as its sha256, like a refresh token), not a JWT, so
  `Authenticate` and `Refresh` cannot accept it by construction. It lives
  `PendingTTL` (5 minutes, a constant), is bound to the account epoch at mint
  and checked again at redemption, is ended by `RevokeAll`, and at most 64
  are held (the oldest is dropped; minting one needs the password).
  `FinishSecondFactor(token, verify)` claims the token under the lock
  before verify runs, so concurrent requests on one token get one call to
  verify between them, and the token is spent whatever verify answers: one
  password buys one guess. verify is handed the account the token was minted
  for, so the caller cannot name another. The epoch is checked again after
  verify, which runs outside the lock. A read-then-spend API was rejected in
  review: concurrent requests could each pass the read and each try a code.
  `PendingUser` reads the account without spending the token, for a passkey
  challenge only; no factor is checked between it and a later call.
- **Local credential.** `IssueLocal` opens a session of `KindLocal`: one
  signed token with a `knd` claim, no refresh token, a `Local` result type
  that `SetCookies` cannot take, and a life of `LocalTTL` (24 hours, a
  constant; the daemon republishes at half). It is verified by
  `Authenticate`, which returns its kind and refuses a token whose kind claim
  disagrees with its session, so the epoch check, `Revoke` and `RevokeAll`
  apply unchanged. Two are kept, the current one and the one before it, so a
  republish does not cut off a command mid-run; a third issue ends the oldest
  and its CSRF entry. Local and browser sessions are capped separately, so
  logins never evict the local credential and a republish never evicts a
  browser. `Logout` does not end it: it belongs to the daemon, and ending it
  would cut off every command on the host until the next republish.
  `AuthenticateRequest` is the request-level check products use: a token
  from the access cookie must be a browser session, so a local credential
  planted in the cookie is refused (amended 2026-12-09, after stem's
  adoption accepted one there because it read the token and called
  `Authenticate` itself).

The option of a command line that re-reads the descriptor on every 401 and
uses the 15-minute access token was rejected: the daemon would mint a browser
session every few minutes, and the browser cap would then evict operators.

Fleet check: stem needs both (AUTHB-STEM-3). Niac has no second factor and
publishes its own random per-start CLI bearer (`internal/api/cli_token.go`),
which is not epoch-bound, so recovery does not end it; adopting `IssueLocal`
would fix that. Trellis has neither need today.

### Amendment 2026-12-16: per-account sessions and TOTP (F-39)

`pkg/session` and `pkg/totp` no longer assume one account, so multi-user seed
can adopt them; the credential store stays single-account.

- `Config.Epoch` takes the account name and is read for the account a token,
  refresh token or pending token belongs to, never under the manager's lock
  (a multi-user product reads a per-user token version from its database).
  An unknown account reads 0 and fails closed. *Amended 2026-12-26:* `Epoch`
  also returns an error. An account that cannot be read is refused with
  `ErrUnavailable` (503) and keeps its sessions; 0 only means that there is no
  such account.
- `RevokeAccount(account)` ends that account's sessions, local credentials,
  pending second-factor tokens and their CSRF entries; `RevokeAll` stays for
  recovery.
- Bounds are per account: 32 browser sessions, 2 local credentials and 8
  pending tokens each, past which the account's own oldest is dropped, with
  totals of 4096, 256 and 1024 as the memory bound across accounts. The
  single global caps above (256 browser, 64 pending) let one account's logins
  evict every other account's.
- `totp.Verifier` holds the last-used step per secret (one account's
  enrolment), checked and set under one lock, with a floor that only rises so
  a clock stepping back cannot reopen a spent step. Keying on the secret
  rather than a caller-passed name means two spellings of one username cannot
  each spend a code, and a new secret starts clean. `Authenticator` verifies
  through one.
- Account names passed to `pkg/session` must be the product's canonical
  stored name: `RevokeAccount` and the bounds match it exactly.

## Consequences

- Stem's TOTP secret, passkeys, passkey user handle and counters survive restart
  and upgrade. `internal/authstate`, its dead-code baseline line, and the
  "in-memory only" comments in stem's auth package are deleted in the adoption
  PR. Niac's twin is deleted by niac's adoption row.
- Foundation takes `pkg/credstore`, using `securedir` and `passkey` and adding no
  new dependency (`crypto/aes`, `crypto/cipher`, `crypto/rand` and `crypto/sha256`
  are standard library).
- Each passkey sign-in is an encrypted write. For a single operator that is a
  few writes a day.
- A lost key file with a present data file is unrecoverable by design. Recovery
  does not help, since it also needs the store; the operator deletes the sealed
  file and re-runs setup. The error text says so.
- Seed does not adopt the store; the shared setup code, recovery, policy, limiter
  and session slices still reach it.

## Remaining design B slices

Estimates are one engineer-day each, rough, and cover the owner-approved
order. They add to roughly 25 days, above the 19 quoted on 2026-11-27, because
that figure counted adoption as one line.

| # | Slice | Home | Days |
| --- | --- | --- | --- |
| 1 | `pkg/credstore` plus stem adoption (this ADR) | foundation, stem | 3.5 |
| 2 | Setup-code file: issue, validate, consume, with an expiry parameter | foundation | 1.5 |
| 3 | Recovery token file; clears second factors through credstore | foundation | 1.5 |
| 4 | Password policy: length, zxcvbn, HIBP opt-in and off by default | foundation | 2 |
| 5 | Lockout and login limiter, mechanism only; port stem #2160 | foundation | 2 |
| 6 | Session JWT, cookies, revocation list, epoch check | foundation | 3 |
| 7 | TOTP, durable through credstore | foundation | 1.5 |
| 8 | `auth.forbidden` emitter | foundation | 0.5 |
| 9 | Stem remainder: headless `stem setup --generate-password`, env password removal, slices 2–8 | stem | 2 |
| 10 | Trellis adoption: credstore, setup code, drop env password, drop loopback no-auth | trellis | 2.5 |
| 11 | Niac human login: credstore, setup, sessions, loopback no-auth removal, tokens stay for automation | niac-go | 4 |
| 12 | Seed adoption of slices 2–8 where they replace local copies | seed | 1.5 |

Slice 1's adoption row is part of its 3.5 days; stem's remaining work after
slices 2–8 land is slice 9.
