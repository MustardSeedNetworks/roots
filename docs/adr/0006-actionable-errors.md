# ADR 0006 — Actionable errors: one shape, logged at the write site

**Status:** Amended
**Date:** 2026-11-30 (amended 2026-12-07: lockout answer; amended 2026-12-08: details, log scrubber, middleware hints, success writer)

## Context

The owner could not start a niac simulation. The UI flashed "review
configuration" and vanished, and the CLI printed a bare 500 "Failed to start
simulation". The real cause was that interface feth0 did not exist and was not
approved, and no log recorded it. Owner rule, 2026-11-30: every failed action,
in the UI and the CLI, says what happened, why, and the next step. Generic
messages, flash toasts and unlogged causes are defects.

An audit of seed, stem and trellis found the same class of failure in all of
them:

- **seed:** handlers log the cause, then return fixed strings such as "Failed
  to save settings". The UI flattens errors to booleans or "Error saving" and
  never shows the request ID. Login reports a lockout or a 500 as "Invalid
  credentials".
- **stem:** classifies run causes (`classifyRunCause`), but its default
  mapping is a 500 "Failed to execute test".
- **foundation:** the licence package dropped its typed reason, so every
  rejection read "License key is not valid".
- **trellis:** returns typed Connect errors without logging them. The UI
  shows `String(ConnectError)` with its "[code]" prefix and puts survey
  failures in 5-second toasts.

Each product has its own envelope: seed `{error, code, details}`, stem
`{error, code, message}`, and trellis Connect.

## Decision

One wire shape, one closed code set, and one place that logs.

**Shape.** `{code, message, hint, field?, requestId, retryAfter?, details?, text?}`:

- `message` says what happened and why.
- `hint` gives the next step, with the exact command in backticks when one
  exists.
- `requestId` matches the `X-Request-ID` header and the `request_id` field of
  the log line that holds the cause.
- `details` (amended 2026-12-08) lists the individual findings behind an
  input-class failure, one `{field?, reason}` per offending input: a
  configuration refused in three places says so three times. A single
  `field` cannot carry a validation report, and collapsing one into
  `message` loses which input to fix. The list is bounded
  (`apierr.MaxDetails` entries, each reason cut at 500 bytes, and a last
  entry "and N more"), travels in the Connect `Msn-Error` metadata too, and
  `toApiError` reads it.
- `text` (amended 2026-12-25), `{code, values?}`, names what `message` says, so
  a product can word it in the reader's language. The code names the cause, not
  a sentence. Values are strings or finite numbers, never a raw system error, a
  secret or a path (only the path that `message` already names), and whoever
  shows them escapes them. `message` and `hint`
  are still always sent, in English: a script loses nothing, and a client that
  does not know the code shows them. `apierr` does not interpret the code. Each
  product keeps its own, and those of `classify` (`classify.TextCodes()`) start
  with `os_`. The log line carries the code, not the values. Amended 2026-12-26:
  `apierr` names what it words itself, the internal fault and what the shared
  request layer refuses (`apierr.TextCodes()`). The code comes from the
  middleware's own code, never from its message.

**Code set** (`pkg/apierr`). Each code maps to one HTTP status and one Connect
code:

| Code | HTTP | Connect |
| --- | --- | --- |
| `invalid_input`, `config_invalid` | 400 | invalid_argument |
| `unauthenticated` | 401 | unauthenticated |
| `permission_denied`, `interface_not_approved` | 403 | permission_denied |
| `not_found`, `interface_not_found` | 404 | not_found |
| `conflict`, `session_conflict`, `address_conflict` | 409 | already_exists |
| `precondition`, `interface_down` | 422 | failed_precondition |
| `rate_limited` | 429 + `Retry-After` | resource_exhausted |
| `internal` | 500 | internal |
| `unreachable` | 502 | unavailable |
| `unavailable` | 503 | unavailable |

- **niac compatibility.** niac's simulation-start codes (`interface_*`,
  `config_invalid`, `session_conflict`, `address_conflict`,
  `permission_denied`) are members of the set, spelled exactly as niac
  emits them, so niac needs no mapping layer.
- **The 500 rule.** Only `internal` is a 500. Anything the operator can
  correct is a 4xx. A peer or subsystem outside the daemon is a 502 or 503.
- **Lockout** (amended 2026-12-07). A sign-in lockout answers exactly like a
  wrong password: the same `unauthenticated` 401, the same body, no
  `retryAfter` and no `Retry-After`. `pkg/lockout` locks only the real
  account, so a distinct lockout answer (the original `rate_limited` with
  `retryAfter`) tells a caller that the username they guessed exists. The
  shared refusal's `hint` carries the rule instead ("after N failed attempts
  sign-in pauses for M minutes"), so a locked-out operator still learns why.
  The log line and the `auth.forbidden` audit (`reason=locked`) record which
  it was. Busy hashing slots (`lockout.ErrBusy`) stay `rate_limited` with
  `retryAfter`: they are the same for every username.

- A finding in `details` can have a `text` of its own (amended 2026-12-26), under
  the same rules, so one function of a page words both. `reason` is still always
  sent, in English. A finding has no hint: the next step belongs to the error.
  "and N more" is `more_findings` with the number `count`; singular and plural
  are the page's business. `field` is not translated. It is a path into what the
  client sent, such as `devices[2].vlan`: a script goes by it, and the reader
  looks for it in the file, where it has the same name in every language.
- A text has at most `apierr.MaxValues` values. One with more, or with a value of
  another kind, is a mistake in the program: it is not sent, the log line says
  so, and `apierrtest.TextsAreSent` finds it in a product's tests. What sends or
  stores a `Text` outside an error calls `Text.Wire`.

**Logging at the write site.**

- `apierr.Resolve` is the only place a failure is logged. HTTP calls it
  through `apierr.Write`; a trellis Connect interceptor calls it directly.
- 4xx failures log at warn and 5xx at error. Each line carries the code, the
  request ID and the cause. For findings it carries how many there are, their text
  codes, each once, and how many texts could not be sent (amended 2026-12-26).
  It leaves out their fields, reasons and values, which can hold what somebody
  typed.
- A request that its client gave up is no fault (amended 2026-12-26). When the
  request's own context was cancelled and the cause is `context.Canceled`, the
  line is a debug one and the answer is status 499 without a body. A deadline,
  a cancelled context of the handler's own, or a cancellation joined with
  another error (a rollback that failed) is still a failure.
- **Scrubbing the cause** (amended 2026-12-08). A cause can quote
  configuration values a product knows to be secret (an SNMP community, a
  token). A product writes through an `apierr.Resolver` whose `Scrub` hook
  rewrites every cause before it is logged (`redact.Cause`, composed with
  `redact.Values` over the secrets the product knows; ADR 0008), rather than
  scrubbing by hand at
  each call site. The package-level `Resolve`, `Write` and `ErrorFunc` are a
  Resolver with no scrubber.
- An error that is not an `*apierr.Error` becomes `internal`. The client gets
  a generic message plus the request ID, so raw error text, which names
  paths, addresses and internals, never reaches it.
- `apierr.ErrorFunc` puts the registrar's method-gate, panic and CSRF
  responses on the same shape. The status picks the code; the middleware's
  own code picks the hint when apierr knows it (amended 2026-12-08, #319):
  a CSRF refusal is a 403 like a role denial, but its next step is a fresh
  token, not another account. A middleware 500 quotes the request ID.
- `apierr.WriteJSON` writes a success body (amended 2026-12-08, #320). It
  buffers the encoding, so a body that cannot be encoded becomes an
  `internal` answer in this shape, logged with its request ID, instead of a
  plain-text 500 from a product's local `writeJSON`.

**Connect.**

- The code comes from `Code.ConnectCode()` and the message is `message`.
- The remaining fields travel in one error-metadata header, `Msn-Error`,
  holding percent-encoded JSON of at most 8 KB (amended 2026-12-26). WebKit cuts
  a header value at 16 KB without an error, and JSON that was cut would lose the
  hint and the request ID as well. Findings go first, from the end of the list
  and each whole, never only its text, with `more_findings` for how many; then
  the error's own text; then the end of the hint, after a word, or all of it when
  no whole sentence is left. The code and the request ID always arrive.
- Foundation keeps no Connect dependency. Trellis wraps the error in three
  lines.

**Cause classifier** (`pkg/apierr/classify`). This is stem's
`classifyRunCause`, promoted. It recognises a failure by its errno, its
`*fs.PathError` or `*net.OpError`, or a timeout. Windows uses its own WSA and
ERROR_ codes. If none of those match, it falls back to the text that cgo and
packet-capture layers return. The hint depends on the platform:

| Failure | Linux | macOS | Windows |
| --- | --- | --- | --- |
| Raw-socket privilege | `sudo setcap cap_net_raw,cap_net_admin+eip <binary>` | root, and `/dev/bpf*` access | elevated prompt and Npcap |
| Port in use | `ss` | `lsof` | `netstat -ano` |
| Interface list | `ip -br link` | `ifconfig -l` | `Get-NetAdapter` |
| Route check | `ip route get` | `route -n get` | `Find-NetRoute` |

A permission error on a path names the path; it never gets the setcap hint.
An unrecognised error returns nil, and the caller's fallback is `internal`.

**Licence.**

- `pkg/license` returns a typed `Reason`: `malformed`, `bad_signature`,
  `unsupported_version`, `wrong_product`, `unknown_tier`, `code_mismatch`,
  `expired` or `wrong_device`. Each comes with a message and a hint, carried
  on `Info` and `ActivationResult`. The saved-state reason is reachable with
  `errors.As(LoadError(), *RejectError)`.
- The crypto is unchanged. Naming the reason gives a forger nothing: the
  check runs offline against a public key that ships in the binary.
- `wrong_device` cannot be told apart from a damaged state file, because both
  fail the same device-keyed decryption, so its message names both causes.

**Clients.**

- **Normalising errors.** foundation `ui` `toApiError` /
  `responseToApiError` normalise the new shape, both legacy envelopes,
  ConnectError and network failure.
  - It reads `rawMessage` and never shows the "[code]" prefix.
  - A non-OK response is never reported as a network failure, and is never
    replaced by a string the caller supplies.
- **Showing errors.** In `MustardSeedNetworks/.github`, `ActionError` and
  `useActionError` show the result inline next to the action, with
  `role="alert"`.
  - The error stays until the action's inputs change.
  - It shows the hint, the copyable request ID and an optional Retry.
  - A toast is never the only report of a failed primary action.
- **Lint.** A report-only fleet check, `actionable-errors.yml`, flags empty
  or opaque catches, `String(err)` in UI code, toast-only error paths and 5xx
  writes without a log line. Products adopt it, burn the findings down, then
  set `strict: true`.

## Consequences

- **Adoption.** Each product adopts the shape in one plan row ("adopt apierr
  + ActionError"):
  - Replace the local envelope and `writeError` helpers with `apierr.Write`.
  - Pass `apierr.ErrorFunc` to the registrar.
  - Classify OS failures through `classify.Cause`.
  - Swap fixed failure strings for messages that name the cause.
  - Render failures with `ActionError` fed by `toApiError`.
  - Pre-1.0, so there is no compatibility shim for the old envelopes; every
    caller moves in the same change.
- **Closed code set.** Adding a code is a fleet change: an amendment to this
  ADR plus the TypeScript union in foundation `ui`.
- **Raw text.** Error text a handler used to forward verbatim now has to be
  written as an operator sentence, or it reads as `internal`. That is the
  point: the cause goes to the log and the operator gets the next step.
- **Request IDs.** A Connect handler mounted outside the registrar gets a
  fresh request ID per error rather than per request, until trellis threads
  one through its interceptor.
