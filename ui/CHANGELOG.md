# Changelog

## [0.28.1](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.28.0...auth-ui-v0.28.1) (2027-01-01)


### Bug Fixes

* **deps:** update frontend dependencies ([#1052](https://github.com/MustardSeedNetworks/roots/issues/1052)) ([44dd4ae](https://github.com/MustardSeedNetworks/roots/commit/44dd4aef232dd2f6671b00ff94aff4913550fbc6))

## [0.28.0](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.27.1...auth-ui-v0.28.0) (2026-12-27)


### Features

* **apierr:** let a finding name its text by code ([#988](https://github.com/MustardSeedNetworks/roots/issues/988)) ([aa8c351](https://github.com/MustardSeedNetworks/roots/commit/aa8c351de59aed44ea0c22692c7d3eb67a1c5ed2))

## [0.27.1](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.27.0...auth-ui-v0.27.1) (2026-12-26)


### Tests

* **ui-shared:** compare every component with its picture ([#964](https://github.com/MustardSeedNetworks/roots/issues/964)) ([c71430f](https://github.com/MustardSeedNetworks/roots/commit/c71430fae378f850fe242d7709187c69a292e309))

## [0.27.0](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.26.1...auth-ui-v0.27.0) (2026-12-26)


### ⚠ BREAKING CHANGES

* take out the code for earlier certificates and error answers ([#932](https://github.com/MustardSeedNetworks/roots/issues/932))
* **auth-ui:** Manager.RefreshCookies leaves the cookies in place when a refresh is refused. A product that takes the cookie's presence for a session must ask Manager.Renewable instead.

### Features

* **apierr:** give each failure a text code, and do not log abandoned requests as faults ([#896](https://github.com/MustardSeedNetworks/roots/issues/896)) ([768ef6a](https://github.com/MustardSeedNetworks/roots/commit/768ef6a2706c1e60d15e7c1b218271c6ebec72fd))
* **auth-ui:** send every request of a session through one place ([#924](https://github.com/MustardSeedNetworks/roots/issues/924)) ([40ac7d2](https://github.com/MustardSeedNetworks/roots/commit/40ac7d2ef0026d17cd3bed85df2698591a727d77))


### Code Refactoring

* take out the code for earlier certificates and error answers ([#932](https://github.com/MustardSeedNetworks/roots/issues/932)) ([d163dcc](https://github.com/MustardSeedNetworks/roots/commit/d163dcc94b1d4863e70fada89b1aebf2f6e01ab2))

## [0.26.1](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.26.0...auth-ui-v0.26.1) (2026-12-25)


### Tests

* **ui:** give waits and tests the longer limits of the products ([#860](https://github.com/MustardSeedNetworks/roots/issues/860)) ([e4eb668](https://github.com/MustardSeedNetworks/roots/commit/e4eb6680074ae0949f2a797408027381f6f5c75b))

## [0.26.0](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.25.0...auth-ui-v0.26.0) (2026-12-23)


### ⚠ BREAKING CHANGES

* **ui-shared:** useActionError requires normalise, and defaultNormalise is gone.

### Bug Fixes

* **ui-shared:** find palette actions in the chosen language ([#770](https://github.com/MustardSeedNetworks/roots/issues/770)) ([296c70c](https://github.com/MustardSeedNetworks/roots/commit/296c70ca1027a0bfa94558aff12f6a6c7675e011))

## [0.25.0](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.24.0...auth-ui-v0.25.0) (2026-12-23)


### ⚠ BREAKING CHANGES

* **auth-ui:** AuthGateCopy needs rateLimited(seconds), the same copy the sign-in form takes.

### Features

* **auth-ui:** say why the sign-in gate failed, in the page's language ([#743](https://github.com/MustardSeedNetworks/roots/issues/743)) ([c81e2b6](https://github.com/MustardSeedNetworks/roots/commit/c81e2b633cfe58aece6640e7349c1a3113994899)), closes [#727](https://github.com/MustardSeedNetworks/roots/issues/727)

## [0.24.0](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.23.0...auth-ui-v0.24.0) (2026-12-22)


### Features

* **account:** offer to revoke API tokens with a password change ([#720](https://github.com/MustardSeedNetworks/roots/issues/720)) ([29936f2](https://github.com/MustardSeedNetworks/roots/commit/29936f253f5166628484c2efa3a09f7c3acfd31c))


### Bug Fixes

* **session:** keep both tabs signed in when one loses the refresh race ([#711](https://github.com/MustardSeedNetworks/roots/issues/711)) ([2d4ffe3](https://github.com/MustardSeedNetworks/roots/commit/2d4ffe37362f21432210ef466a19ff46474bca79))

## [0.23.0](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.22.0...auth-ui-v0.23.0) (2026-12-22)


### ⚠ BREAKING CHANGES

* **ui:** onSessionChanged gets a RefreshResult (refreshed, refused or undecided) instead of a Response or null, and a request can reject with SessionUndecidedError.

### Features

* **ui:** tell an undecided session refresh from a refused one ([#699](https://github.com/MustardSeedNetworks/roots/issues/699)) ([26b1914](https://github.com/MustardSeedNetworks/roots/commit/26b1914dc485cb060052e8bf9dc78d83878f8ce8))

## [0.22.0](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.21.0...auth-ui-v0.22.0) (2026-12-22)


### Features

* **ui:** share the session refresh in auth-ui ([#686](https://github.com/MustardSeedNetworks/roots/issues/686)) ([5bc3909](https://github.com/MustardSeedNetworks/roots/commit/5bc3909b4426069d6347ae8344af8077581a7151))

## [0.21.0](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.20.0...auth-ui-v0.21.0) (2026-12-22)


### ⚠ BREAKING CHANGES

* **ui:** AccountAdapter.changePassword is required, and ui-shared 0.6.0 is the oldest supported.

### Features

* **ui:** line up text actions with their fields and embed the account page ([#679](https://github.com/MustardSeedNetworks/roots/issues/679)) ([9cd9326](https://github.com/MustardSeedNetworks/roots/commit/9cd93265c5c1921b9d7abe0c791a48d72a3ee72e))

## [0.20.0](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.19.0...auth-ui-v0.20.0) (2026-12-22)


### ⚠ BREAKING CHANGES

* **ui:** adapters supply the new copy strings: passkeys.needsHostName (account), secure.passkeyNeedsHostName (setup), passkeyNeedsHostName (sign-in) and needsHostName (recovery).

### Features

* **ui:** account security for an account with no password ([#670](https://github.com/MustardSeedNetworks/roots/issues/670)) ([6c3478c](https://github.com/MustardSeedNetworks/roots/commit/6c3478c42e25099fa0bf57f4780cf06c7b9074b9))
* **ui:** say a passkey needs a host name when the browser refuses the address ([#667](https://github.com/MustardSeedNetworks/roots/issues/667)) ([334f3a3](https://github.com/MustardSeedNetworks/roots/commit/334f3a394bddde6a4df2d56155ed77e7394f385d))

## [0.19.0](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.18.1...auth-ui-v0.19.0) (2026-12-22)


### Features

* **ui:** add accessibility checks for browser tests, fix the readiness link's contrast (FR-A11Y) ([#660](https://github.com/MustardSeedNetworks/roots/issues/660)) ([a5158c6](https://github.com/MustardSeedNetworks/roots/commit/a5158c6c8cdbefefc74d0d92854074c0cc742a78))

## [0.18.1](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.18.0...auth-ui-v0.18.1) (2026-12-21)


### Bug Fixes

* **ui:** a wrong sign-in code asks for the password again (F-102) ([#613](https://github.com/MustardSeedNetworks/roots/issues/613)) ([d25021e](https://github.com/MustardSeedNetworks/roots/commit/d25021e7d0a05273121a9a300fdfc203e1e604e0))

## [0.18.0](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.17.0...auth-ui-v0.18.0) (2026-12-21)


### Features

* **ui:** share the restart wait screen in auth-ui (F-58) ([#623](https://github.com/MustardSeedNetworks/roots/issues/623)) ([4c23834](https://github.com/MustardSeedNetworks/roots/commit/4c2383449b62f3b5e96d46254c6f990e3f989b2a))


### Bug Fixes

* **ui:** focus auth-ui headings in the commit that shows them (F-103) ([#612](https://github.com/MustardSeedNetworks/roots/issues/612)) ([43cdae6](https://github.com/MustardSeedNetworks/roots/commit/43cdae63f1076fd69818eed832ea7fe1072d36bf))
* **ui:** move focus to a step heading in the commit that shows it ([#594](https://github.com/MustardSeedNetworks/roots/issues/594)) ([731786e](https://github.com/MustardSeedNetworks/roots/commit/731786ec0158c9fc21fef5aa8628cc5babb2b68f))

## [0.17.0](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.16.1...auth-ui-v0.17.0) (2026-12-21)


### ⚠ BREAKING CHANGES

* **auth-ui:** TotpCapability.begin and PasskeyCapability.begin in ./setup take (password, signal) instead of (signal).

### Features

* **auth-ui:** give the setup factor begin the claim password ([#588](https://github.com/MustardSeedNetworks/roots/issues/588)) ([c508971](https://github.com/MustardSeedNetworks/roots/commit/c508971c2f21ebe3dbd63971d8c7df3ca32b5afe))

## [0.16.1](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.16.0...auth-ui-v0.16.1) (2026-12-21)


### Miscellaneous

* **deps:** lock file maintenance ([#578](https://github.com/MustardSeedNetworks/roots/issues/578)) ([38a9244](https://github.com/MustardSeedNetworks/roots/commit/38a9244ab448e21a3b938a4fc34e5fc348826d4c))

## [0.16.0](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.15.0...auth-ui-v0.16.0) (2026-12-21)


### ⚠ BREAKING CHANGES

* **auth-ui:** @mustardseednetworks/auth-ui/contracts is removed; ./signin replaces its SignInAdapter.

### Features

* **auth-ui:** public ReadinessPanel for the wizard and Settings (F-90) ([#564](https://github.com/MustardSeedNetworks/roots/issues/564)) ([8077adc](https://github.com/MustardSeedNetworks/roots/commit/8077adc826bbcef4a3fc9515e6c096ab45600cd4))
* **auth-ui:** shared account-security page (UI-AUTH-3) ([#563](https://github.com/MustardSeedNetworks/roots/issues/563)) ([9faf0c1](https://github.com/MustardSeedNetworks/roots/commit/9faf0c1ff4d6c43afa60538f9d82d39f0b623d26))
* **auth-ui:** shared sign-in, file recovery and auth gate (F-60) ([#559](https://github.com/MustardSeedNetworks/roots/issues/559)) ([09518b3](https://github.com/MustardSeedNetworks/roots/commit/09518b3305a665f776e86459b14fdbce8836c5b8)), closes [#558](https://github.com/MustardSeedNetworks/roots/issues/558)

## [0.15.0](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.14.0...auth-ui-v0.15.0) (2026-12-21)


### Features

* **auth-ui:** passkey recovery page, setup-code copy, readiness procedures (F-84, F-86-F-88) ([#555](https://github.com/MustardSeedNetworks/roots/issues/555)) ([38707f2](https://github.com/MustardSeedNetworks/roots/commit/38707f2e10368fa2edc1f2c5e64bbf5f3a726818))

## [0.14.0](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.13.0...auth-ui-v0.14.0) (2026-12-20)


### Features

* **auth-ui:** shared first-run setup wizard (FR-F2) ([#526](https://github.com/MustardSeedNetworks/roots/issues/526)) ([31fdba5](https://github.com/MustardSeedNetworks/roots/commit/31fdba5e4ffa6a342421a75d06bb20e307041069))

## [0.13.0](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.12.0...auth-ui-v0.13.0) (2026-12-20)


### ⚠ BREAKING CHANGES

* **update:** update.Settings{Check, Automatic} is replaced by Settings{Mode}; Settings.Automatic is now a method. A missing settings file now means checking on. setupcode.CompleteRequest requires updates.

### Features

* **recovery:** reset a forgotten password with a passkey (FR-F5) ([#515](https://github.com/MustardSeedNetworks/roots/issues/515)) ([5fba862](https://github.com/MustardSeedNetworks/roots/commit/5fba8626faa95231d42f9b1612bb1ab0bb3fdd0d))
* **update:** updates on by default, changelog and operator rollback (FR-F4) ([#520](https://github.com/MustardSeedNetworks/roots/issues/520)) ([cf4b79e](https://github.com/MustardSeedNetworks/roots/commit/cf4b79e781de14ea220383c24ad2f55cfa3e3ed3))

## [0.12.0](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.11.0...auth-ui-v0.12.0) (2026-12-19)


### ⚠ BREAKING CHANGES

* update.Checker drops Client for Transport and requires SetupComplete (nil keeps it from ever calling out); update.Due takes a setup predicate.

### Features

* first-run link, host readiness and the callout gate (FR-F1) ([#498](https://github.com/MustardSeedNetworks/roots/issues/498)) ([f129fff](https://github.com/MustardSeedNetworks/roots/commit/f129fff9678f88b33058534c3286474db5561206))

## [0.11.0](https://github.com/MustardSeedNetworks/roots/compare/auth-ui-v0.10.0...auth-ui-v0.11.0) (2026-12-18)


### Features

* rename the module to github.com/MustardSeedNetworks/roots ([#493](https://github.com/MustardSeedNetworks/roots/issues/493)) ([7b8cdb4](https://github.com/MustardSeedNetworks/roots/commit/7b8cdb4f978bb729725bdddc07819d42b4826cf3)), closes [#492](https://github.com/MustardSeedNetworks/roots/issues/492)

## [0.10.0](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.9.0...auth-ui-v0.10.0) (2026-12-17)


### Features

* **ui-shared:** ship the shared page components as a package ([#482](https://github.com/MustardSeedNetworks/foundation/issues/482)) ([7bd77da](https://github.com/MustardSeedNetworks/foundation/commit/7bd77da807d0becb44374a81c0aa29744258d932)), closes [#481](https://github.com/MustardSeedNetworks/foundation/issues/481)

## [0.9.0](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.8.2...auth-ui-v0.9.0) (2026-12-17)


### Features

* **setupcode,recovery:** one first-run and recovery wire contract ([#479](https://github.com/MustardSeedNetworks/foundation/issues/479)) ([fb77c6d](https://github.com/MustardSeedNetworks/foundation/commit/fb77c6dc7fa8271867e26cbd33c1e8555ae3c4a1))

## [0.8.2](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.8.1...auth-ui-v0.8.2) (2026-12-17)


### Miscellaneous

* **deps:** lock file maintenance ([#197](https://github.com/MustardSeedNetworks/foundation/issues/197)) ([7f951de](https://github.com/MustardSeedNetworks/foundation/commit/7f951de41283f4dc6081eadddfb25f98850a65db))

## [0.8.1](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.8.0...auth-ui-v0.8.1) (2026-12-16)


### Bug Fixes

* **ui:** move vite to 8.4.2 for GHSA-p4f5-76q4-ffq7 ([#463](https://github.com/MustardSeedNetworks/foundation/issues/463)) ([31d9561](https://github.com/MustardSeedNetworks/foundation/commit/31d95615b21be856a7509ca87d85f3792902486a)), closes [#462](https://github.com/MustardSeedNetworks/foundation/issues/462)

## [0.8.0](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.7.2...auth-ui-v0.8.0) (2026-12-16)


### Features

* **topology-map:** shared topology map package in ui/ ([#449](https://github.com/MustardSeedNetworks/foundation/issues/449)) ([a21a1f9](https://github.com/MustardSeedNetworks/foundation/commit/a21a1f9e7e1273582fdf09f746e0dd5028b83d1a))

## [0.7.2](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.7.1...auth-ui-v0.7.2) (2026-12-15)


### Miscellaneous

* **deps:** update dependency @biomejs/biome to v2.6.2 ([#192](https://github.com/MustardSeedNetworks/foundation/issues/192)) ([7944e28](https://github.com/MustardSeedNetworks/foundation/commit/7944e28770d7d91d99a693f69a76d7c8b0f7ba9d))

## [0.7.1](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.7.0...auth-ui-v0.7.1) (2026-12-15)


### Bug Fixes

* **ci:** rebase majors only on conflict ([#418](https://github.com/MustardSeedNetworks/foundation/issues/418)) ([7452240](https://github.com/MustardSeedNetworks/foundation/commit/7452240102d60ddd5221be917fbd8f83891d5b89))

## [0.7.0](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.6.0...auth-ui-v0.7.0) (2026-12-14)


### Features

* **securedir:** one host-step shape for setup and recovery pages ([#403](https://github.com/MustardSeedNetworks/foundation/issues/403)) ([265fc26](https://github.com/MustardSeedNetworks/foundation/commit/265fc26e7bed2a95d482e9c7ccf23103b5e7833e)), closes [#402](https://github.com/MustardSeedNetworks/foundation/issues/402)

## [0.6.0](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.5.0...auth-ui-v0.6.0) (2026-12-14)


### Features

* **reexec:** restart loop, startedAt contract and the browser's wait ([#400](https://github.com/MustardSeedNetworks/foundation/issues/400)) ([03b6e25](https://github.com/MustardSeedNetworks/foundation/commit/03b6e25187441853e9504de622375653650ccff5))

## [0.5.0](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.4.1...auth-ui-v0.5.0) (2026-12-14)


### Features

* **stepup:** password step-up for actions that change the host ([#395](https://github.com/MustardSeedNetworks/foundation/issues/395)) ([07f31e3](https://github.com/MustardSeedNetworks/foundation/commit/07f31e3218dabdd8ac177880ba42ab2ebac24035))

## [0.4.1](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.4.0...auth-ui-v0.4.1) (2026-12-14)


### Miscellaneous

* **deps:** update node.js to v26.15.0 ([#392](https://github.com/MustardSeedNetworks/foundation/issues/392)) ([e1d579f](https://github.com/MustardSeedNetworks/foundation/commit/e1d579f7516b4d33531560fc60607543ba44e751))

## [0.4.0](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.3.1...auth-ui-v0.4.0) (2026-12-08)


### Features

* **apierr:** per-input details and a log scrubber hook (ADR 0006 amendment) ([#343](https://github.com/MustardSeedNetworks/foundation/issues/343)) ([9f1e0c7](https://github.com/MustardSeedNetworks/foundation/commit/9f1e0c73515b9e85128a29b0680ac9ee17c01a08))

## [0.3.1](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.3.0...auth-ui-v0.3.1) (2026-12-07)


### Miscellaneous

* **deps:** update node.js to v26.14.0 ([#312](https://github.com/MustardSeedNetworks/foundation/issues/312)) ([06a594a](https://github.com/MustardSeedNetworks/foundation/commit/06a594a803f3ba3f32f22f2ba856cd6a211411e3))

## [0.3.0](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.2.7...auth-ui-v0.3.0) (2026-11-30)


### Features

* **ui:** normalise every product's error shape with toApiError ([#292](https://github.com/MustardSeedNetworks/foundation/issues/292)) ([ecca512](https://github.com/MustardSeedNetworks/foundation/commit/ecca5125ddff258ac6e8eec705a513e7b6b9e24f))

## [0.2.7](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.2.6...auth-ui-v0.2.7) (2026-11-25)


### Miscellaneous

* **deps:** update npm to v12.2.3 ([#230](https://github.com/MustardSeedNetworks/foundation/issues/230)) ([caf8d8c](https://github.com/MustardSeedNetworks/foundation/commit/caf8d8cdf8bf9702171d3cd6306572d6be91452f))

## [0.2.6](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.2.5...auth-ui-v0.2.6) (2026-11-17)


### Miscellaneous

* **deps:** update node.js to v26.13.1 ([#212](https://github.com/MustardSeedNetworks/foundation/issues/212)) ([d3a5193](https://github.com/MustardSeedNetworks/foundation/commit/d3a5193936ce30b77c8680c03aee41944be0f99b))

## [0.2.5](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.2.4...auth-ui-v0.2.5) (2026-11-12)


### Miscellaneous

* **deps:** update npm to v12.2.2 ([#207](https://github.com/MustardSeedNetworks/foundation/issues/207)) ([ad6d7a1](https://github.com/MustardSeedNetworks/foundation/commit/ad6d7a16d128f20261e93ac16550a673228d62d4))

## [0.2.4](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.2.3...auth-ui-v0.2.4) (2026-11-04)


### Miscellaneous

* **deps:** update node.js to v26.13.0 ([#198](https://github.com/MustardSeedNetworks/foundation/issues/198)) ([4fac4ce](https://github.com/MustardSeedNetworks/foundation/commit/4fac4ce7f872adfa9fac43a7dc27d81395bf0292))

## [0.2.3](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.2.2...auth-ui-v0.2.3) (2026-10-30)


### Miscellaneous

* **deps:** lock file maintenance ([#193](https://github.com/MustardSeedNetworks/foundation/issues/193)) ([7fe92eb](https://github.com/MustardSeedNetworks/foundation/commit/7fe92ebdaed2c1827016d0e6c504430b3ffbe5b1))

## [0.2.2](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.2.1...auth-ui-v0.2.2) (2026-10-28)


### Miscellaneous

* **deps:** lock file maintenance ([#133](https://github.com/MustardSeedNetworks/foundation/issues/133)) ([4a2efa9](https://github.com/MustardSeedNetworks/foundation/commit/4a2efa950135d3a95a468e8e1739509b296c2c52))

## [0.2.1](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.2.0...auth-ui-v0.2.1) (2026-10-28)


### Miscellaneous

* **deps:** update node.js to v26.12.1 ([#187](https://github.com/MustardSeedNetworks/foundation/issues/187)) ([adb6183](https://github.com/MustardSeedNetworks/foundation/commit/adb6183900d9b1178c36abc087bc5236261c1ef1))

## [0.2.0](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.1.5...auth-ui-v0.2.0) (2026-10-27)


### Features

* **auth-ui:** ship as a GitHub release asset instead of npm ([#150](https://github.com/MustardSeedNetworks/foundation/issues/150)) ([48afad6](https://github.com/MustardSeedNetworks/foundation/commit/48afad6633af264b12830b409fa24416f69287fc))

## [0.1.5](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.1.4...auth-ui-v0.1.5) (2026-10-23)


### Miscellaneous

* **deps:** update frontend toolchain to v5.0.5 ([#173](https://github.com/MustardSeedNetworks/foundation/issues/173)) ([002d326](https://github.com/MustardSeedNetworks/foundation/commit/002d326690e45c18e798b5df13f55c5c8ab93c73))

## [0.1.4](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.1.3...auth-ui-v0.1.4) (2026-10-23)


### Miscellaneous

* **deps:** update npm to v12.2.1 ([#174](https://github.com/MustardSeedNetworks/foundation/issues/174)) ([eda0581](https://github.com/MustardSeedNetworks/foundation/commit/eda058197c089e703a6694b15276644cbf606ed8))

## [0.1.3](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.1.2...auth-ui-v0.1.3) (2026-10-21)


### Miscellaneous

* **deps:** update node.js to v26.12.0 ([#162](https://github.com/MustardSeedNetworks/foundation/issues/162)) ([8d1bd38](https://github.com/MustardSeedNetworks/foundation/commit/8d1bd3894a5c1d2232690641bd4ee777c42812ab))

## [0.1.2](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.1.1...auth-ui-v0.1.2) (2026-10-20)


### Miscellaneous

* **deps:** update frontend toolchain to v5.0.4 ([#157](https://github.com/MustardSeedNetworks/foundation/issues/157)) ([7a141b0](https://github.com/MustardSeedNetworks/foundation/commit/7a141b0b05f7de600015e1760e923e2a1c1062cf))

## [0.1.1](https://github.com/MustardSeedNetworks/foundation/compare/auth-ui-v0.1.0...auth-ui-v0.1.1) (2026-10-17)


### Miscellaneous

* **deps:** update dependency @types/node to v26.6.5 ([#131](https://github.com/MustardSeedNetworks/foundation/issues/131)) ([4563cad](https://github.com/MustardSeedNetworks/foundation/commit/4563cad8096feea4eb641e89f2c24f4c0df3692d))

## 0.1.0 (2026-10-17)


### Features

* prepare independent auth UI releases ([#91](https://github.com/MustardSeedNetworks/foundation/issues/91)) ([3cd7291](https://github.com/MustardSeedNetworks/foundation/commit/3cd72919eb520090cdf981df8b7595ad473b0743))
* **ui:** bootstrap shared authentication package ([#88](https://github.com/MustardSeedNetworks/foundation/issues/88)) ([e21098e](https://github.com/MustardSeedNetworks/foundation/commit/e21098ec5b82149c1bb479b2987f6c44b2f1d961))


### Bug Fixes

* **deps:** build with Go 1.27.2 and source-map-js 1.2.2 ([#112](https://github.com/MustardSeedNetworks/foundation/issues/112)) ([b6f2786](https://github.com/MustardSeedNetworks/foundation/commit/b6f27867addddb9cd1eab8b0be0f414d6a5244da)), closes [#111](https://github.com/MustardSeedNetworks/foundation/issues/111)
* **release:** start auth-ui at 0.1.0 and undo the 1.x releases ([#143](https://github.com/MustardSeedNetworks/foundation/issues/143)) ([fae26a4](https://github.com/MustardSeedNetworks/foundation/commit/fae26a473043385d0924485af68bf14d408c1f80))


### Miscellaneous

* **deps:** lock file maintenance ([#106](https://github.com/MustardSeedNetworks/foundation/issues/106)) ([3737863](https://github.com/MustardSeedNetworks/foundation/commit/3737863963430eb645c9674156b83aa3cb842c9f))
* **deps:** lock file maintenance ([#119](https://github.com/MustardSeedNetworks/foundation/issues/119)) ([4512dad](https://github.com/MustardSeedNetworks/foundation/commit/4512dad90aced8ec55717ee3c7d96cfc0726cf32))
* **deps:** update frontend toolchain ([#102](https://github.com/MustardSeedNetworks/foundation/issues/102)) ([c57f880](https://github.com/MustardSeedNetworks/foundation/commit/c57f880b9496b01556826b2b61572d5cf529a484))
* **deps:** update frontend toolchain to v5 ([#105](https://github.com/MustardSeedNetworks/foundation/issues/105)) ([fbae398](https://github.com/MustardSeedNetworks/foundation/commit/fbae39819f0614d69bd86a96c41b0edbc6b328ba))
* **deps:** update npm to v12.2.0 ([#104](https://github.com/MustardSeedNetworks/foundation/issues/104)) ([8e34263](https://github.com/MustardSeedNetworks/foundation/commit/8e3426392422bf7e69afaa174e01d7ab01ee16d9))
* release main ([#141](https://github.com/MustardSeedNetworks/foundation/issues/141)) ([0d56e58](https://github.com/MustardSeedNetworks/foundation/commit/0d56e58b10a7da7960fd86b02b4f72a1362b94f6))
* release main ([#144](https://github.com/MustardSeedNetworks/foundation/issues/144)) ([0fa81c9](https://github.com/MustardSeedNetworks/foundation/commit/0fa81c961f7bf0304a4042dab57e800efb7e0ff9))
