# Changelog

## [0.84.0](https://github.com/MustardSeedNetworks/roots/compare/v0.83.0...v0.84.0) (2027-01-01)


### ⚠ BREAKING CHANGES

* **fleet:** a product passes its logger, siblings.Handler(logger).
* **msihelper:** httpserver.RestoreCertAccess is gone. Give setupcode.CLI.Repairs the method servicefiles.Layout.Restore instead, which takes the backups too.
* **nl80211:** `TriggerScan` returns the covered channels and an error. `ErrOtherScan` is a finished scan that another program chose. Seed ignores the channels and goes on to `ScanResults` with `ErrOtherScan` as it does without an error; failing on it would lose networks it shows today. Trellis does the same, and takes a place as silent only on the channels of a scan of its own.

### Features

* **iperf3:** one search for the iperf3 a product runs ([#994](https://github.com/MustardSeedNetworks/roots/issues/994)) ([8c68bf5](https://github.com/MustardSeedNetworks/roots/commit/8c68bf52306152890701d1d954c06c55d6b0c517))
* **nl80211:** say which channels a scan covered ([#1025](https://github.com/MustardSeedNetworks/roots/issues/1025)) ([9c7cc40](https://github.com/MustardSeedNetworks/roots/commit/9c7cc40792c272d91fab675fc3df3d8b59940223))
* **update:** look for other package programs before an update ([#1016](https://github.com/MustardSeedNetworks/roots/issues/1016)) ([8da7d97](https://github.com/MustardSeedNetworks/roots/commit/8da7d977b9032842ed25319af28c986e7311f041))
* **update:** wait for room on the disk of the data too ([#1014](https://github.com/MustardSeedNetworks/roots/issues/1014)) ([152a200](https://github.com/MustardSeedNetworks/roots/commit/152a2004ad62cd1fc3a73bf96a4b2f3cb264aadd))


### Bug Fixes

* **atomicfile:** wait for a reader to finish on Windows ([#1006](https://github.com/MustardSeedNetworks/roots/issues/1006)) ([f23a7fc](https://github.com/MustardSeedNetworks/roots/commit/f23a7fc3ebd791a50868d12ee9916186e9ab63a3))
* **corewlan:** say when macOS could not scan ([#1018](https://github.com/MustardSeedNetworks/roots/issues/1018)) ([84e2f72](https://github.com/MustardSeedNetworks/roots/commit/84e2f720da8382cad41427a2eb7a902a1826c136))
* **credstore:** recover by itself once the disk can be read ([#1010](https://github.com/MustardSeedNetworks/roots/issues/1010)) ([bb16de7](https://github.com/MustardSeedNetworks/roots/commit/bb16de7660ae55704d03e1887d1a66cf5d9ebad6))
* **fleet:** log why the other products could not be looked up ([#1048](https://github.com/MustardSeedNetworks/roots/issues/1048)) ([08f5d18](https://github.com/MustardSeedNetworks/roots/commit/08f5d18a75698c947a735ab603df0ee6d70fbc98))
* **msihelper:** check the service's folders before stopping it ([#1031](https://github.com/MustardSeedNetworks/roots/issues/1031)) ([5dd83c2](https://github.com/MustardSeedNetworks/roots/commit/5dd83c208a38ade363f8ec12930936b3b633d4ee))
* **msihelper:** let the next copy of a program start ([#1004](https://github.com/MustardSeedNetworks/roots/issues/1004)) ([50e5afb](https://github.com/MustardSeedNetworks/roots/commit/50e5afb2f69d002abbbc2677507efe2aa25e1f59))
* **msihelper:** remove a waiting update request from the data folder on uninstall ([#1027](https://github.com/MustardSeedNetworks/roots/issues/1027)) ([601b59a](https://github.com/MustardSeedNetworks/roots/commit/601b59a03f7279608b6be68a4bc05372a6a1bae8))
* **opendir:** open only a folder ([#1037](https://github.com/MustardSeedNetworks/roots/issues/1037)) ([a5acbb0](https://github.com/MustardSeedNetworks/roots/commit/a5acbb010d76b34b006db2daec0bece70d68c143))
* **recovery:** use a recovery request once ([#1008](https://github.com/MustardSeedNetworks/roots/issues/1008)) ([597a822](https://github.com/MustardSeedNetworks/roots/commit/597a8224e9cc3010e953210c4aacafef058ba609))
* **supportbundle:** tell a restored file from its original ([#998](https://github.com/MustardSeedNetworks/roots/issues/998)) ([c8098d7](https://github.com/MustardSeedNetworks/roots/commit/c8098d7ce3a7616417269c804cc8cd5be9eb2fd7))
* **update:** accept a data folder behind an administrator's link ([#1035](https://github.com/MustardSeedNetworks/roots/issues/1035)) ([e1158f0](https://github.com/MustardSeedNetworks/roots/commit/e1158f0638a9867a46801f1e69c0546782be2a71))
* **update:** accept a data folder's name with a slash at its end ([#1039](https://github.com/MustardSeedNetworks/roots/issues/1039)) ([73ea50d](https://github.com/MustardSeedNetworks/roots/commit/73ea50d72a230703fbaeebcd3f98fa33252316d6))
* **update:** finish an interrupted update without its kept package ([#1029](https://github.com/MustardSeedNetworks/roots/issues/1029)) ([8165094](https://github.com/MustardSeedNetworks/roots/commit/8165094d59769961cd10da75276c5594dd2725bc))
* **update:** install verified packages where rpm asks for a signature ([#1002](https://github.com/MustardSeedNetworks/roots/issues/1002)) ([d305729](https://github.com/MustardSeedNetworks/roots/commit/d3057299856291d2319f573effacdf1298a1fce6))
* **update:** keep a request, and a stopped service, as they were ([#1042](https://github.com/MustardSeedNetworks/roots/issues/1042)) ([27d4bb8](https://github.com/MustardSeedNetworks/roots/commit/27d4bb8cba29b6cf6efc841659955cef562f8e56))
* **update:** keep a stopped service stopped, and wait for other installers ([#1024](https://github.com/MustardSeedNetworks/roots/issues/1024)) ([c27c63d](https://github.com/MustardSeedNetworks/roots/commit/c27c63dac80074004c0762673b9271746fb89de9))
* **update:** keep what was set aside of a kept file when an update is undone ([#1044](https://github.com/MustardSeedNetworks/roots/issues/1044)) ([aa307a5](https://github.com/MustardSeedNetworks/roots/commit/aa307a50ae38087eab91556d18105203b6d3c429))
* **update:** let a later release wait for the package manager too ([#1023](https://github.com/MustardSeedNetworks/roots/issues/1023)) ([fa18f2e](https://github.com/MustardSeedNetworks/roots/commit/fa18f2e86387fb02e20c0778718cc3ea86921b2c))
* **update:** name all the room that an undoing needs ([#1050](https://github.com/MustardSeedNetworks/roots/issues/1050)) ([232cc87](https://github.com/MustardSeedNetworks/roots/commit/232cc87e3f41bf9dc598f2fa58e0e3afbb8d3055))


### Tests

* **securedir:** give a test without rights a folder that it can reach ([#1041](https://github.com/MustardSeedNetworks/roots/issues/1041)) ([6f71ac3](https://github.com/MustardSeedNetworks/roots/commit/6f71ac35e7b6018f337234e57dd124911500711e))


### Continuous Integration

* cut updates off only for a change that can affect it ([#1012](https://github.com/MustardSeedNetworks/roots/issues/1012)) ([c48bacb](https://github.com/MustardSeedNetworks/roots/commit/c48bacb1e6f5034e465da1c3c2325c1851c11809))
* run the tests of pkg/update in three processes ([#991](https://github.com/MustardSeedNetworks/roots/issues/991)) ([f9f112e](https://github.com/MustardSeedNetworks/roots/commit/f9f112e324e69ac6d884e338e12b242a34ae0312))

## [0.83.0](https://github.com/MustardSeedNetworks/roots/compare/v0.82.0...v0.83.0) (2026-12-27)


### ⚠ BREAKING CHANGES

* **supportbundle:** supportbundle.Swap is now Replacement, and NewReplacement(dir) makes one. dir is the directory whose instance lock the caller holds. A product whose restore uses another directory calls Recover(dir) before it opens the data in it.

### Bug Fixes

* **supportbundle:** finish a restore that was cut off ([#992](https://github.com/MustardSeedNetworks/roots/issues/992)) ([d6596ef](https://github.com/MustardSeedNetworks/roots/commit/d6596efa86497f15e95154469f24784ff05465aa))
* **update:** keep Windows from starting the service in an upgrade ([#990](https://github.com/MustardSeedNetworks/roots/issues/990)) ([d73f193](https://github.com/MustardSeedNetworks/roots/commit/d73f193858529c3093b17ca6d6a8ac602ab1edab))

## [0.82.0](https://github.com/MustardSeedNetworks/roots/compare/v0.81.0...v0.82.0) (2026-12-27)


### ⚠ BREAKING CHANGES

* **update:** stop looking for the files of earlier updaters ([#976](https://github.com/MustardSeedNetworks/roots/issues/976))

### Features

* **apierr:** let a finding name its text by code ([#988](https://github.com/MustardSeedNetworks/roots/issues/988)) ([aa8c351](https://github.com/MustardSeedNetworks/roots/commit/aa8c351de59aed44ea0c22692c7d3eb67a1c5ed2))
* **apierr:** name what the shared request layer refuses ([#984](https://github.com/MustardSeedNetworks/roots/issues/984)) ([80b85bc](https://github.com/MustardSeedNetworks/roots/commit/80b85bc3bb8ae5c73ee6158b2d971d0dd23e78d9))
* **fileformat:** read and replace files that only the service may change ([#983](https://github.com/MustardSeedNetworks/roots/issues/983)) ([be28789](https://github.com/MustardSeedNetworks/roots/commit/be287895377c5f32313c8227c5774196723c2326))
* **license:** number the state, and keep one that cannot be used ([#985](https://github.com/MustardSeedNetworks/roots/issues/985)) ([d0c5d79](https://github.com/MustardSeedNetworks/roots/commit/d0c5d795dba4dc71ce5c232d361840f12bbcebc7))
* **update:** read records of a later format, and keep those that cannot be read ([#977](https://github.com/MustardSeedNetworks/roots/issues/977)) ([ec91c8d](https://github.com/MustardSeedNetworks/roots/commit/ec91c8d69bfd80953e47b20954b0c3432337d764))


### Bug Fixes

* **msihelper:** let the notes go with a service that is just being removed ([#981](https://github.com/MustardSeedNetworks/roots/issues/981)) ([a7a6334](https://github.com/MustardSeedNetworks/roots/commit/a7a63344592dcf286145f3f09ab95489fa48c494))


### Code Refactoring

* **update:** stop looking for the files of earlier updaters ([#976](https://github.com/MustardSeedNetworks/roots/issues/976)) ([658e983](https://github.com/MustardSeedNetworks/roots/commit/658e9832288ced46a3816f2b6fd4e8cceb371f62))

## [0.81.0](https://github.com/MustardSeedNetworks/roots/compare/v0.80.0...v0.81.0) (2026-12-26)


### ⚠ BREAKING CHANGES

* **msihelper:** the settings that the helper is built with need the upgradeCode of the product.
* **update:** StartWindowsTask is gone. Use NewStarter with the product, whose WindowsTask names the scheduled task.
* **session:** Config.Epoch is func(context.Context, string) (uint64, error). Answer session.ErrUnavailable 503, not 401.
* **license:** refuse withdrawn keys and start a trial once ([#947](https://github.com/MustardSeedNetworks/roots/issues/947))

### Features

* **securedir:** run tests where only administrators can write ([#963](https://github.com/MustardSeedNetworks/roots/issues/963)) ([4b9a660](https://github.com/MustardSeedNetworks/roots/commit/4b9a6606fe8d4526af0d7d2df07e9fda207083da))
* **sse:** send event streams that end with the session ([#957](https://github.com/MustardSeedNetworks/roots/issues/957)) ([67a8ec3](https://github.com/MustardSeedNetworks/roots/commit/67a8ec32c8fe8c3dee90732dba1bf9c8ad9bedf4))
* **update:** say when nothing would start the updater ([#945](https://github.com/MustardSeedNetworks/roots/issues/945)) ([8f7bede](https://github.com/MustardSeedNetworks/roots/commit/8f7bede0b593c5069ecc188788525993ef6a89c3))
* **update:** settle again while the host keeps running ([#966](https://github.com/MustardSeedNetworks/roots/issues/966)) ([09e8a90](https://github.com/MustardSeedNetworks/roots/commit/09e8a90fdd26a089f474d77afe500308bf7e2af1))
* **wlanapi:** join a network with a profile that is not saved ([#956](https://github.com/MustardSeedNetworks/roots/issues/956)) ([4480d3f](https://github.com/MustardSeedNetworks/roots/commit/4480d3f01f2ab5a113739a1125f5769c7cf4d149))


### Bug Fixes

* **license:** refuse withdrawn keys and start a trial once ([#947](https://github.com/MustardSeedNetworks/roots/issues/947)) ([dc7796e](https://github.com/MustardSeedNetworks/roots/commit/dc7796e0db355861fa9104d287eeee78004158d0))
* **msihelper:** end programs that start after others were ended ([#965](https://github.com/MustardSeedNetworks/roots/issues/965)) ([8073add](https://github.com/MustardSeedNetworks/roots/commit/8073adda728ed64d78dc4a50fd2c0d6a8ac28dce))
* **msihelper:** finish cleanly after an interrupted upgrade ([#974](https://github.com/MustardSeedNetworks/roots/issues/974)) ([7fccd09](https://github.com/MustardSeedNetworks/roots/commit/7fccd09dd4d9a859c4dc8ba680b3661dcbbb61ef))
* **session:** keep the session when its account cannot be read ([#949](https://github.com/MustardSeedNetworks/roots/issues/949)) ([c80e9dc](https://github.com/MustardSeedNetworks/roots/commit/c80e9dc33b632db04021cbe4229d8750bee2403c))
* **update:** keep the copy from before an update undone by hand ([#958](https://github.com/MustardSeedNetworks/roots/issues/958)) ([55faf31](https://github.com/MustardSeedNetworks/roots/commit/55faf310265e14902293d22dbdf36774e99dcf52))
* **winservice:** stop a service that Windows starts again ([#962](https://github.com/MustardSeedNetworks/roots/issues/962)) ([c31c593](https://github.com/MustardSeedNetworks/roots/commit/c31c593af92cc7c3592d7b4325578fc844adcac6))


### Performance Improvements

* **update:** do not wait in tests, and look a privilege up once ([#970](https://github.com/MustardSeedNetworks/roots/issues/970)) ([3b0009f](https://github.com/MustardSeedNetworks/roots/commit/3b0009fafe630a9eeb5d30eeaa06aa1ff88ac7fe))


### Tests

* **ui-shared:** compare every component with its picture ([#964](https://github.com/MustardSeedNetworks/roots/issues/964)) ([c71430f](https://github.com/MustardSeedNetworks/roots/commit/c71430fae378f850fe242d7709187c69a292e309))

## [0.80.0](https://github.com/MustardSeedNetworks/roots/compare/v0.79.0...v0.80.0) (2026-12-26)


### ⚠ BREAKING CHANGES

* **update:** start an update only if it can be undone ([#920](https://github.com/MustardSeedNetworks/roots/issues/920))
* take out the code for earlier certificates and error answers ([#932](https://github.com/MustardSeedNetworks/roots/issues/932))
* **auth-ui:** Manager.RefreshCookies leaves the cookies in place when a refresh is refused. A product that takes the cookie's presence for a session must ask Manager.Renewable instead.
* **truststore:** Record.Read returns the accepted and the refused certificates, and Record.Write takes a list of certificates.
* **update:** update.LoadRollbackPoint takes the running release.

### Features

* **apierr:** give each failure a text code, and do not log abandoned requests as faults ([#896](https://github.com/MustardSeedNetworks/roots/issues/896)) ([768ef6a](https://github.com/MustardSeedNetworks/roots/commit/768ef6a2706c1e60d15e7c1b218271c6ebec72fd))
* **apierr:** name the header in a refused CSRF token's answer ([#912](https://github.com/MustardSeedNetworks/roots/issues/912)) ([2e127bb](https://github.com/MustardSeedNetworks/roots/commit/2e127bba419939e9933729bc6dbb447fa3d069e5))
* **auth-ui:** send every request of a session through one place ([#924](https://github.com/MustardSeedNetworks/roots/issues/924)) ([40ac7d2](https://github.com/MustardSeedNetworks/roots/commit/40ac7d2ef0026d17cd3bed85df2698591a727d77))
* **clihelp:** show a product's command examples as Windows takes them ([37cfd28](https://github.com/MustardSeedNetworks/roots/commit/37cfd2809ec132effdf24b76605097c94a1a8001))
* **fileformat:** number stored files and leave a refused one as it is ([#910](https://github.com/MustardSeedNetworks/roots/issues/910)) ([6d9312e](https://github.com/MustardSeedNetworks/roots/commit/6d9312e6c77b4932344ae3bbadfe5907b4f8e2bc))
* **logsetup:** keep the last lines of the log in memory ([#915](https://github.com/MustardSeedNetworks/roots/issues/915)) ([43c428c](https://github.com/MustardSeedNetworks/roots/commit/43c428cb70b8077f7f4def417e3d89bc0bd52e80))
* **msihelper:** do the Windows installer's steps in one small program ([#943](https://github.com/MustardSeedNetworks/roots/issues/943)) ([70afc68](https://github.com/MustardSeedNetworks/roots/commit/70afc68fd223d28df1301e2b0358cb65c3840011))
* **nl80211:** report how old a scan entry is, and give up on a dial without an answer ([#927](https://github.com/MustardSeedNetworks/roots/issues/927)) ([f042eae](https://github.com/MustardSeedNetworks/roots/commit/f042eae80fade88711fbd2c040f3b2dcf7d0d15e))
* **pdfdoc:** print any name in a report and write it in the reader's language ([#922](https://github.com/MustardSeedNetworks/roots/issues/922)) ([76ec3e8](https://github.com/MustardSeedNetworks/roots/commit/76ec3e8f31b9e73fdd928bc5437b746b595476ed))
* **securedir:** create a file under the next free name ([#916](https://github.com/MustardSeedNetworks/roots/issues/916)) ([9b3acc9](https://github.com/MustardSeedNetworks/roots/commit/9b3acc958428c7e29cf76948ad18d699dd0b0373))
* **securedir:** tell whether two paths are one file ([#885](https://github.com/MustardSeedNetworks/roots/issues/885)) ([4269dc4](https://github.com/MustardSeedNetworks/roots/commit/4269dc47faa15f30be1f7502e551eae543e19058))
* **stopwatch:** measure short times precisely on Windows too ([#940](https://github.com/MustardSeedNetworks/roots/issues/940)) ([d80758b](https://github.com/MustardSeedNetworks/roots/commit/d80758b433da39b56a3da7b9e7049507d88c26b5))
* **update:** start an update only if it can be undone ([#920](https://github.com/MustardSeedNetworks/roots/issues/920)) ([62b31ee](https://github.com/MustardSeedNetworks/roots/commit/62b31ee2845461b9c01b8bdc98edf1ab9589e37c))
* **winservice:** leave a service stopped that needs its operator ([#886](https://github.com/MustardSeedNetworks/roots/issues/886)) ([86e297d](https://github.com/MustardSeedNetworks/roots/commit/86e297df87f74b0de2769b1e5a8febff155f70d6))
* **winservice:** say why a service stopped or refused to start ([#875](https://github.com/MustardSeedNetworks/roots/issues/875)) ([ad46298](https://github.com/MustardSeedNetworks/roots/commit/ad46298fe21137ee33c117bda8f2c36b1d2106e8))
* **wlanapi:** read and change a Windows computer's Wi-Fi without netsh ([#934](https://github.com/MustardSeedNetworks/roots/issues/934)) ([7498d6a](https://github.com/MustardSeedNetworks/roots/commit/7498d6ae317d5399757e022f6914aaa4a90d2819))


### Bug Fixes

* **instance:** say why a file with a second name is refused ([#897](https://github.com/MustardSeedNetworks/roots/issues/897)) ([4405ada](https://github.com/MustardSeedNetworks/roots/commit/4405ada703091648385f3b8d07b52137bb94ca98))
* **redact:** leave identifiers whole when looking for card numbers ([#904](https://github.com/MustardSeedNetworks/roots/issues/904)) ([87724d8](https://github.com/MustardSeedNetworks/roots/commit/87724d816ffd91db2cd71588777f81d7def4657f))
* **securedir:** refuse a directory in place of a file the same on Windows ([37cfd28](https://github.com/MustardSeedNetworks/roots/commit/37cfd2809ec132effdf24b76605097c94a1a8001))
* **setupcode:** refuse a password file that is not plain UTF-8 ([37cfd28](https://github.com/MustardSeedNetworks/roots/commit/37cfd2809ec132effdf24b76605097c94a1a8001))
* **truststore:** change the Windows root store without PowerShell ([#905](https://github.com/MustardSeedNetworks/roots/issues/905)) ([a3e7033](https://github.com/MustardSeedNetworks/roots/commit/a3e7033ae7c0a292394759d328c40f7d3f09c53b))
* **truststore:** end the recorded trust when the served certificate cannot be read ([#919](https://github.com/MustardSeedNetworks/roots/issues/919)) ([0be5a1c](https://github.com/MustardSeedNetworks/roots/commit/0be5a1c90cec0c15e448d8506628ee51ecfa480e))
* **truststore:** remove only the certificates install-ca trusted ([#888](https://github.com/MustardSeedNetworks/roots/issues/888)) ([3d86cf0](https://github.com/MustardSeedNetworks/roots/commit/3d86cf05fec07777c197abf33ecf8fad3254e71e))
* **truststore:** say on Windows who must own the certificate's folder ([#930](https://github.com/MustardSeedNetworks/roots/issues/930)) ([ee29918](https://github.com/MustardSeedNetworks/roots/commit/ee29918ea7d9b6a7eae7016655bf9af8850f7bc4))
* **update:** in rare cases a cut-off update on a Mac left the service stopped ([#902](https://github.com/MustardSeedNetworks/roots/issues/902)) ([a7a0eac](https://github.com/MustardSeedNetworks/roots/commit/a7a0eacff18f0a6701a1ebd191fd32c5ae73aac1))
* **update:** keep the way back if an update is cut off, from the next update on ([#899](https://github.com/MustardSeedNetworks/roots/issues/899)) ([f68d415](https://github.com/MustardSeedNetworks/roots/commit/f68d41517901dc17ecd4a7c9a99e6589b7aab02f))
* **update:** leave a kept entry that is a link where it is ([#893](https://github.com/MustardSeedNetworks/roots/issues/893)) ([5a5bc4e](https://github.com/MustardSeedNetworks/roots/commit/5a5bc4ea67c396315be8dc51e362d05a036835ef))
* **update:** offer to roll back only when it can work ([#883](https://github.com/MustardSeedNetworks/roots/issues/883)) ([2f1beae](https://github.com/MustardSeedNetworks/roots/commit/2f1beaefaa6e4d0fc951a6bb8035ecddbdf98db5))
* **update:** refuse a link in the data on Windows without a service ([#907](https://github.com/MustardSeedNetworks/roots/issues/907)) ([048198e](https://github.com/MustardSeedNetworks/roots/commit/048198ed0b6be55900ebdc618b1a448eaf671956))
* **winservice:** send a stop again until Windows takes it ([#939](https://github.com/MustardSeedNetworks/roots/issues/939)) ([c385606](https://github.com/MustardSeedNetworks/roots/commit/c385606b87da6db08938949d2e422ddb666c0e9b))


### Code Refactoring

* take out the code for earlier certificates and error answers ([#932](https://github.com/MustardSeedNetworks/roots/issues/932)) ([d163dcc](https://github.com/MustardSeedNetworks/roots/commit/d163dcc94b1d4863e70fada89b1aebf2f6e01ab2))


### Continuous Integration

* run every job in the nightly run and hold releases on a red one ([#935](https://github.com/MustardSeedNetworks/roots/issues/935)) ([183b465](https://github.com/MustardSeedNetworks/roots/commit/183b465e8002f31634da6bb095cd1cbdfcaf2f7b))
* run whole packages as root, so that no test is left out by its name ([#881](https://github.com/MustardSeedNetworks/roots/issues/881)) ([9674225](https://github.com/MustardSeedNetworks/roots/commit/967422557e9389691f1dff6d00c72d836421f365))


### Miscellaneous

* **deps:** update mustardseednetworks/.github action to v1.42.0 ([#928](https://github.com/MustardSeedNetworks/roots/issues/928)) ([d867d3c](https://github.com/MustardSeedNetworks/roots/commit/d867d3c17c58c3e86b6af903feed498fd29f9fbe))

## [0.79.0](https://github.com/MustardSeedNetworks/roots/compare/v0.78.0...v0.79.0) (2026-12-25)


### ⚠ BREAKING CHANGES

* **update:** update.Method has a new function, Down, which test doubles of the whole interface need.
* **update:** update.Detect takes the running release.
* **securedir:** CreateFile and ReplaceFile take serviceDirs, and setupcode.CLI.RestoreAccess is replaced by Repairs.
* **license:** every fingerprint changes, so a license or a trial saved by an earlier release cannot be opened; activate the license key again. A host without a machine identity is an error. DeviceFingerprint keeps only Platform and Hash.
* **update:** work on the service's own certificate and data directory ([#840](https://github.com/MustardSeedNetworks/roots/issues/840))

### Features

* **securedir:** write and repair archives in a service's own folder ([#858](https://github.com/MustardSeedNetworks/roots/issues/858)) ([c0ac9ec](https://github.com/MustardSeedNetworks/roots/commit/c0ac9ec2afb97b8589e5c10298b53c9ac85e3d75))
* **update:** follow a service that an installer started ([#874](https://github.com/MustardSeedNetworks/roots/issues/874)) ([36d3b86](https://github.com/MustardSeedNetworks/roots/commit/36d3b8667de0205bfb324f8cac82a8455f9c08a2))
* **update:** say when the previous release is being put back ([#842](https://github.com/MustardSeedNetworks/roots/issues/842)) ([a42a558](https://github.com/MustardSeedNetworks/roots/commit/a42a5585eeb9baee62a104a833ff6e1a35d2c0ee))
* **update:** work on the service's own certificate and data directory ([#840](https://github.com/MustardSeedNetworks/roots/issues/840)) ([9f70d41](https://github.com/MustardSeedNetworks/roots/commit/9f70d41508d6b94b7e288054729a63e692f0fe7c))


### Bug Fixes

* **hostservice:** keep hand starts out of a service's folders ([#856](https://github.com/MustardSeedNetworks/roots/issues/856)) ([0c5836f](https://github.com/MustardSeedNetworks/roots/commit/0c5836fe63a2fe1393479336bb9b45c46524c951))
* **instance:** let a service start while an update asks for it ([9652463](https://github.com/MustardSeedNetworks/roots/commit/96524636aa7017502d3733182f79f8b7195513e6))
* **instance:** try for a second before saying that the service is already running, so such a command answers a second later ([9652463](https://github.com/MustardSeedNetworks/roots/commit/96524636aa7017502d3733182f79f8b7195513e6))
* **license:** bind a license to the machine identity alone ([#849](https://github.com/MustardSeedNetworks/roots/issues/849)) ([b9aa733](https://github.com/MustardSeedNetworks/roots/commit/b9aa733b5deb180b5f712df5107ff1ba22138c85))
* **update:** find a windows service's settings again after a cut ([#845](https://github.com/MustardSeedNetworks/roots/issues/845)) ([28df91e](https://github.com/MustardSeedNetworks/roots/commit/28df91e53f3d2612c9a361f398cda6e538f6eeaa))
* **update:** put the program back after an update that was cut off ([#852](https://github.com/MustardSeedNetworks/roots/issues/852)) ([a1fbef4](https://github.com/MustardSeedNetworks/roots/commit/a1fbef4e2d660c17961da4dccd1b3e9fa2a9ca40))
* **update:** remove the entry that a cut-off removal leaves in Windows ([#854](https://github.com/MustardSeedNetworks/roots/issues/854)) ([a408870](https://github.com/MustardSeedNetworks/roots/commit/a408870e627540df2e85834e27472bf2e8f23995))
* **update:** remove the folder of an update that was cut off before it began ([#848](https://github.com/MustardSeedNetworks/roots/issues/848)) ([89b97ee](https://github.com/MustardSeedNetworks/roots/commit/89b97eee35e53055160642854650ea52818c1b7b))
* **update:** tell the install method which release runs ([#877](https://github.com/MustardSeedNetworks/roots/issues/877)) ([ef17c4d](https://github.com/MustardSeedNetworks/roots/commit/ef17c4d1131cfa62c7e297568287fa3f7a24abf4))
* **update:** update while the service is stopped ([#879](https://github.com/MustardSeedNetworks/roots/issues/879)) ([29fdafd](https://github.com/MustardSeedNetworks/roots/commit/29fdafdae63bb54cea8889d36621bf6b0d1125fd))
* **winservice:** name the repair in the entry about a refused start ([#861](https://github.com/MustardSeedNetworks/roots/issues/861)) ([f58f74e](https://github.com/MustardSeedNetworks/roots/commit/f58f74e5c462cc2f18642f0745420c0521394a59))


### Tests

* **ui:** give waits and tests the longer limits of the products ([#860](https://github.com/MustardSeedNetworks/roots/issues/860)) ([e4eb668](https://github.com/MustardSeedNetworks/roots/commit/e4eb6680074ae0949f2a797408027381f6f5c75b))


### Continuous Integration

* pull the hosts of the update test by digest ([#853](https://github.com/MustardSeedNetworks/roots/issues/853)) ([5485d56](https://github.com/MustardSeedNetworks/roots/commit/5485d56af3f859b805c8789014abddc48641b75e))
* run the Windows tests with the temp folder on the fast disk ([#826](https://github.com/MustardSeedNetworks/roots/issues/826)) ([69f65d3](https://github.com/MustardSeedNetworks/roots/commit/69f65d32a21d1ae1757393e2c794ed36970dc0f1))
* take the signed-in users' right off the Windows test disk ([#851](https://github.com/MustardSeedNetworks/roots/issues/851)) ([9a71273](https://github.com/MustardSeedNetworks/roots/commit/9a712732600a261ee1e9ea43b8d8b982fdf3f385))
* **update:** share the cut-off test out over three machines ([#864](https://github.com/MustardSeedNetworks/roots/issues/864)) ([0f16894](https://github.com/MustardSeedNetworks/roots/commit/0f16894c6ae8d8f7bb48b3c012c4a7e1c9a4893b))


### Miscellaneous

* **deps:** update mustardseednetworks/.github action to v1.40.0 ([#862](https://github.com/MustardSeedNetworks/roots/issues/862)) ([2754982](https://github.com/MustardSeedNetworks/roots/commit/27549821d376e814bd5330e1195c0552e5cb5bf4))

## [0.78.0](https://github.com/MustardSeedNetworks/roots/compare/v0.77.0...v0.78.0) (2026-12-24)


### ⚠ BREAKING CHANGES

* **route:** a product with such a route sets Config.AuthAgain. One with a body cap over 1 MiB also sets SelfRecheck and calls route.Recheck.

### Features

* **nl80211:** add, tune and remove a monitor interface ([#828](https://github.com/MustardSeedNetworks/roots/issues/828)) ([1f9bff9](https://github.com/MustardSeedNetworks/roots/commit/1f9bff9333c4a9d4775756eb97100a7405c46f4d))
* **route:** check the caller next to the handler too ([#816](https://github.com/MustardSeedNetworks/roots/issues/816)) ([cd30637](https://github.com/MustardSeedNetworks/roots/commit/cd306375b0c3155d41f1ac3862dbdbcdca079186))
* **update:** do not install an undone update again by itself ([#827](https://github.com/MustardSeedNetworks/roots/issues/827)) ([bcc57aa](https://github.com/MustardSeedNetworks/roots/commit/bcc57aaa205d2cc29eb9b75aa7d318d18d20e089))
* **update:** say what the service logged when an update is undone ([#830](https://github.com/MustardSeedNetworks/roots/issues/830)) ([2fc96f0](https://github.com/MustardSeedNetworks/roots/commit/2fc96f00382468e7151235bdaf29dc648bef7da9))
* **update:** wait for a release that is still starting ([#818](https://github.com/MustardSeedNetworks/roots/issues/818)) ([da9aa2f](https://github.com/MustardSeedNetworks/roots/commit/da9aa2fffa8af89d5ab8f5b5a2eef3613b8f94a4))


### Bug Fixes

* **oidc:** keep addresses in errors short ([#833](https://github.com/MustardSeedNetworks/roots/issues/833)) ([a10e33c](https://github.com/MustardSeedNetworks/roots/commit/a10e33c17c3320b66cedc3a2eb0e45b810606639))
* **securedir:** advise a repair only for what an administrator had access to ([#835](https://github.com/MustardSeedNetworks/roots/issues/835)) ([86e09df](https://github.com/MustardSeedNetworks/roots/commit/86e09dfe20194e9d0cbdbca4afd9aef27bb8095a))
* **securedir:** restore the access of a service's files on setup reset ([#823](https://github.com/MustardSeedNetworks/roots/issues/823)) ([76079b6](https://github.com/MustardSeedNetworks/roots/commit/76079b63e2467a4c02c7696c61fcc2a36ba9c5e0))
* **update:** clean log lines of terminal codes before they are kept ([#839](https://github.com/MustardSeedNetworks/roots/issues/839)) ([856a4bd](https://github.com/MustardSeedNetworks/roots/commit/856a4bd39dfb325266a05814e55b936b49600aab))
* **update:** give up on a download that stalls ([#821](https://github.com/MustardSeedNetworks/roots/issues/821)) ([30458df](https://github.com/MustardSeedNetworks/roots/commit/30458df002a989320d3f63be1963e0f7bfd0f117))
* **update:** install after Windows has undone a cut-off package ([#837](https://github.com/MustardSeedNetworks/roots/issues/837)) ([349416b](https://github.com/MustardSeedNetworks/roots/commit/349416b75d6309f31901bb2e8144c3389bee4f14))
* **update:** repair a Windows release installed from a renamed file ([#836](https://github.com/MustardSeedNetworks/roots/issues/836)) ([76ee725](https://github.com/MustardSeedNetworks/roots/commit/76ee725a6f005bc3ae894891685d0cf9dd2947af))
* **update:** say when an update or a rollback cannot be finished ([#831](https://github.com/MustardSeedNetworks/roots/issues/831)) ([1152c67](https://github.com/MustardSeedNetworks/roots/commit/1152c679e10b15c60975f16ab28df01a5d5f2218))


### Tests

* **update:** own the files as the products do on Windows ([#813](https://github.com/MustardSeedNetworks/roots/issues/813)) ([cb17f28](https://github.com/MustardSeedNetworks/roots/commit/cb17f285610823ae5ac4b57a75301f3bd226bbb0))


### Miscellaneous

* **deps:** update mustardseednetworks/.github action to v1.39.0 ([#739](https://github.com/MustardSeedNetworks/roots/issues/739)) ([a3ffb7a](https://github.com/MustardSeedNetworks/roots/commit/a3ffb7ac8c0cb1058e78afd9f7cfb4f4dc14c5b2))

## [0.77.0](https://github.com/MustardSeedNetworks/roots/compare/v0.76.1...v0.77.0) (2026-12-23)


### ⚠ BREAKING CHANGES

* **update:** Lock.SetPort is now Lock.SetAddr, which takes the address the service listens on.
* **update:** keep the update's own files where only root can write ([#765](https://github.com/MustardSeedNetworks/roots/issues/765))

### Features

* **license:** say when a paid license ends, before and after ([#779](https://github.com/MustardSeedNetworks/roots/issues/779)) ([7aea235](https://github.com/MustardSeedNetworks/roots/commit/7aea235950a7a4706805d12ab8c34674a80a2c9a))
* run commands on a service's data as the account that owns it ([#763](https://github.com/MustardSeedNetworks/roots/issues/763)) ([cd95789](https://github.com/MustardSeedNetworks/roots/commit/cd95789020c7ba56169ccacf02e68b0f52aa747c))
* **runas:** name the account that controls a path ([#789](https://github.com/MustardSeedNetworks/roots/issues/789)) ([504993f](https://github.com/MustardSeedNetworks/roots/commit/504993fa149de130a268e9b12648ff5d0f50db24))
* **runas:** read a file of the service's while still root ([#780](https://github.com/MustardSeedNetworks/roots/issues/780)) ([93b8c5e](https://github.com/MustardSeedNetworks/roots/commit/93b8c5e11ff814293876b8308735cd5ddab284a5))
* **supportbundle:** scrub a secret in every form it is written ([#806](https://github.com/MustardSeedNetworks/roots/issues/806)) ([09514fc](https://github.com/MustardSeedNetworks/roots/commit/09514fc56c6478732b09dc912d0af7e7760c266f))
* **update:** ask a service for its health where it listens ([652d59c](https://github.com/MustardSeedNetworks/roots/commit/652d59c6b1a9efd6a94254d091d4fc7c8136af4c))
* **update:** keep the update's own files where only root can write ([#765](https://github.com/MustardSeedNetworks/roots/issues/765)) ([c4b8bb0](https://github.com/MustardSeedNetworks/roots/commit/c4b8bb0c4efc9a8cd4c67b38a706a7db1ca95940))
* **update:** look for the provenance under its new name ([#807](https://github.com/MustardSeedNetworks/roots/issues/807)) ([58a94b5](https://github.com/MustardSeedNetworks/roots/commit/58a94b57a42227f176994f433b5212bb9a27ad3e))


### Bug Fixes

* **httpserver:** keep serving after a temporary accept error ([#782](https://github.com/MustardSeedNetworks/roots/issues/782)) ([75fda52](https://github.com/MustardSeedNetworks/roots/commit/75fda52693cfea9ab065b5f89a8fbbd649096399))
* **httpserver:** keep serving after every temporary accept error ([#801](https://github.com/MustardSeedNetworks/roots/issues/801)) ([581662c](https://github.com/MustardSeedNetworks/roots/commit/581662c25b186db8a5fec01fb453163c4be0dfdb))
* **redact:** log addresses without their credentials ([#803](https://github.com/MustardSeedNetworks/roots/issues/803)) ([81892d7](https://github.com/MustardSeedNetworks/roots/commit/81892d785a184c758102c4f6ed6176d9e9434900))
* **runas:** read no file through a link on Windows ([#799](https://github.com/MustardSeedNetworks/roots/issues/799)) ([71acef6](https://github.com/MustardSeedNetworks/roots/commit/71acef67b5da3f9780e0e20949ef5ad6de2b7d19))
* **setupcode:** keep setup reset inside the service's own tree ([#774](https://github.com/MustardSeedNetworks/roots/issues/774)) ([b90b2c5](https://github.com/MustardSeedNetworks/roots/commit/b90b2c5d32abd49bff5edb23c905e931804b506c))
* **update:** finish an older release's update after going back to it ([#791](https://github.com/MustardSeedNetworks/roots/issues/791)) ([0215734](https://github.com/MustardSeedNetworks/roots/commit/0215734a350ce2ef28d3880637ba38c3d6fa9ea8))
* **update:** keep a release installed by hand after an undone update ([#804](https://github.com/MustardSeedNetworks/roots/issues/804)) ([708fa3a](https://github.com/MustardSeedNetworks/roots/commit/708fa3a6b88bed59fe6ba560dcf7e5b45a404efd))
* **update:** keep the service's environment through a cut-off update ([#749](https://github.com/MustardSeedNetworks/roots/issues/749)) ([8c44c7f](https://github.com/MustardSeedNetworks/roots/commit/8c44c7f2f9521d5638820ad7ea0095340bfb1390)), closes [#748](https://github.com/MustardSeedNetworks/roots/issues/748)
* **update:** leave the service running that the package has started ([#776](https://github.com/MustardSeedNetworks/roots/issues/776)) ([d402059](https://github.com/MustardSeedNetworks/roots/commit/d40205980b9dbabfba233879379c0615142cc444))
* **update:** let a second update by an older release be rolled back ([#795](https://github.com/MustardSeedNetworks/roots/issues/795)) ([c66c4e1](https://github.com/MustardSeedNetworks/roots/commit/c66c4e129d7ce32b578186bbc5108ac19819df8a)), closes [#793](https://github.com/MustardSeedNetworks/roots/issues/793)
* **update:** list the installed packages from one thread on Windows ([#810](https://github.com/MustardSeedNetworks/roots/issues/810)) ([8f00814](https://github.com/MustardSeedNetworks/roots/commit/8f008142358649040561201cb84d589c9c35ce85))
* **update:** never let a rollback wait ([#787](https://github.com/MustardSeedNetworks/roots/issues/787)) ([b51b6e6](https://github.com/MustardSeedNetworks/roots/commit/b51b6e627219c1a450655d8bdbc63c9028a8df26))
* **update:** read the update files as regular files only ([#767](https://github.com/MustardSeedNetworks/roots/issues/767)) ([cc23d90](https://github.com/MustardSeedNetworks/roots/commit/cc23d902c9029acff205c81ef9ce8b97baf1fdbf))
* **update:** refuse an update the windows service would not start after ([#777](https://github.com/MustardSeedNetworks/roots/issues/777)) ([3baaa6c](https://github.com/MustardSeedNetworks/roots/commit/3baaa6ce220fda7cfb222a7c5abbce43d6d4c2c3))
* **update:** say when it cannot tell whether an update was cut off ([#798](https://github.com/MustardSeedNetworks/roots/issues/798)) ([e27177d](https://github.com/MustardSeedNetworks/roots/commit/e27177d9b53b5b41391481795b8b6050e1aee715))
* **update:** suggest deleting only the updater's own folders ([#809](https://github.com/MustardSeedNetworks/roots/issues/809)) ([10e50c1](https://github.com/MustardSeedNetworks/roots/commit/10e50c18ff78eb62894073616278911de7b9c6e4))


### Tests

* **update:** run the macOS recovery steps for a cut-off update ([#751](https://github.com/MustardSeedNetworks/roots/issues/751)) ([4b149b5](https://github.com/MustardSeedNetworks/roots/commit/4b149b51dce359fe0df062a6cf28bb903c7d2398)), closes [#750](https://github.com/MustardSeedNetworks/roots/issues/750)


### Continuous Integration

* run Update Cut Off for a release only in the merge queue ([#794](https://github.com/MustardSeedNetworks/roots/issues/794)) ([39dd2c8](https://github.com/MustardSeedNetworks/roots/commit/39dd2c8ce879152c6c546efae8b6536ba14caf6e))

## [0.76.1](https://github.com/MustardSeedNetworks/roots/compare/v0.76.0...v0.76.1) (2026-12-23)


### Bug Fixes

* **instance:** open the lock through its directory, and only a file of its own ([#753](https://github.com/MustardSeedNetworks/roots/issues/753)) ([1dcdc3f](https://github.com/MustardSeedNetworks/roots/commit/1dcdc3f46ae445a5ff0000f5f6fe27d9e3a3d75b))
* **update:** keep a release that was installed over a stuck update ([#761](https://github.com/MustardSeedNetworks/roots/issues/761)) ([485f11d](https://github.com/MustardSeedNetworks/roots/commit/485f11d5a257648fbe9304a22caf6517dc73ce3c))
* **update:** let the service start in the recovery test on windows ([#747](https://github.com/MustardSeedNetworks/roots/issues/747)) ([cb70757](https://github.com/MustardSeedNetworks/roots/commit/cb707570fff7988b1b83e6cd71989654f7803956))
* **update:** put the data back where it cannot be swapped in one step ([#758](https://github.com/MustardSeedNetworks/roots/issues/758)) ([21a74a2](https://github.com/MustardSeedNetworks/roots/commit/21a74a2b58d883b80d000ae27a94ee2d7634e758))
* **update:** save what an addition could not do when the update is undone ([#730](https://github.com/MustardSeedNetworks/roots/issues/730)) ([b478a26](https://github.com/MustardSeedNetworks/roots/commit/b478a261594cd1941a18bc6fba7c6c65f8e1b356))
* **update:** take the macos service out of launchd while updating ([#755](https://github.com/MustardSeedNetworks/roots/issues/755)) ([2384328](https://github.com/MustardSeedNetworks/roots/commit/2384328f8af122aa2cc1d6d8fb81288389910756))


### Continuous Integration

* run the update cut-off tests only for their own inputs ([#745](https://github.com/MustardSeedNetworks/roots/issues/745)) ([9c032d7](https://github.com/MustardSeedNetworks/roots/commit/9c032d7cb84bf869619eccabdf43748bee316ca1))

## [0.76.0](https://github.com/MustardSeedNetworks/roots/compare/v0.75.0...v0.76.0) (2026-12-23)


### ⚠ BREAKING CHANGES

* **update:** AfterRestore is given the prepared directory and not the data directory, and may run twice after an attempt that was cut short.

### Features

* **update:** add --settle, for a run after every boot ([#737](https://github.com/MustardSeedNetworks/roots/issues/737)) ([2bf2534](https://github.com/MustardSeedNetworks/roots/commit/2bf2534778829a58b0a8cd0608269b8000c89366))
* **update:** keep what changed on the older release when a rollback fails ([#725](https://github.com/MustardSeedNetworks/roots/issues/725)) ([cfc52d9](https://github.com/MustardSeedNetworks/roots/commit/cfc52d91c6113c1d1d502c07fcfdb57ff8688212))


### Bug Fixes

* **httpserver:** serve a certificate signed by its own limited authority ([#722](https://github.com/MustardSeedNetworks/roots/issues/722)) ([7d755cf](https://github.com/MustardSeedNetworks/roots/commit/7d755cf5b062a906db7cb737a5aed95f08d130fc))
* **securedir:** keep a written file through a power cut ([#733](https://github.com/MustardSeedNetworks/roots/issues/733)) ([098ea72](https://github.com/MustardSeedNetworks/roots/commit/098ea722fa4724b6513490fbfaf84f49bde7f4d8))
* **update,ifpolicy:** limit unpacked size and set directory modes explicitly ([#728](https://github.com/MustardSeedNetworks/roots/issues/728)) ([7aef527](https://github.com/MustardSeedNetworks/roots/commit/7aef5275d35c374ed500a205a4d6f1a4b9daf981))
* **update:** settle an update that was cut short ([#717](https://github.com/MustardSeedNetworks/roots/issues/717)) ([aac752f](https://github.com/MustardSeedNetworks/roots/commit/aac752f78e572736ff68047e55543230c442f098))
* **update:** wait for a file that is briefly in use on Windows ([#735](https://github.com/MustardSeedNetworks/roots/issues/735)) ([a124af6](https://github.com/MustardSeedNetworks/roots/commit/a124af653c8296aa17bcbda2fb28043c080f4c5a))

## [0.75.0](https://github.com/MustardSeedNetworks/roots/compare/v0.74.0...v0.75.0) (2026-12-22)


### Features

* **update:** keep named files across a rollback, and finish one cut short ([#709](https://github.com/MustardSeedNetworks/roots/issues/709)) ([c31b5a7](https://github.com/MustardSeedNetworks/roots/commit/c31b5a7bebe60e229ead3d4cd49a69c030dc8160)), closes [#707](https://github.com/MustardSeedNetworks/roots/issues/707)


### Bug Fixes

* **deps:** update pkcs7 past two published advisories ([#714](https://github.com/MustardSeedNetworks/roots/issues/714)) ([4fec015](https://github.com/MustardSeedNetworks/roots/commit/4fec0159506ab37e4eed9a0eca1532654d77416c))
* **session:** keep both tabs signed in when one loses the refresh race ([#711](https://github.com/MustardSeedNetworks/roots/issues/711)) ([2d4ffe3](https://github.com/MustardSeedNetworks/roots/commit/2d4ffe37362f21432210ef466a19ff46474bca79))
* **truststore:** trust a packaged service's own certificate ([#710](https://github.com/MustardSeedNetworks/roots/issues/710)) ([4c6c1c7](https://github.com/MustardSeedNetworks/roots/commit/4c6c1c7719f28cd5d260af91c750d99d454ab260))

## [0.74.0](https://github.com/MustardSeedNetworks/roots/compare/v0.73.0...v0.74.0) (2026-12-22)


### Features

* **update:** let a product add its own work to an update ([#694](https://github.com/MustardSeedNetworks/roots/issues/694)) ([b9e138a](https://github.com/MustardSeedNetworks/roots/commit/b9e138ae46c73180663c96e2a9bc9af0e04cb0fb)), closes [#692](https://github.com/MustardSeedNetworks/roots/issues/692)


### Bug Fixes

* **oidc:** do not follow redirects on the code exchange ([#705](https://github.com/MustardSeedNetworks/roots/issues/705)) ([20047b1](https://github.com/MustardSeedNetworks/roots/commit/20047b1c0765f2f6bf91ae02969092c9634cb373)), closes [#702](https://github.com/MustardSeedNetworks/roots/issues/702)
* **update:** keep a manual install from racing the service's own trigger ([#696](https://github.com/MustardSeedNetworks/roots/issues/696)) ([a59e3bd](https://github.com/MustardSeedNetworks/roots/commit/a59e3bd6b69323b495a6d10759c2d3d98cd599bf))


### Tests

* use made-up network names in fixtures ([#701](https://github.com/MustardSeedNetworks/roots/issues/701)) ([4021205](https://github.com/MustardSeedNetworks/roots/commit/402120554fa916491f93886d18b75e72e51de030))


### Miscellaneous

* **deps:** update mustardseednetworks/.github action to v1.34.0 ([#665](https://github.com/MustardSeedNetworks/roots/issues/665)) ([c1d2296](https://github.com/MustardSeedNetworks/roots/commit/c1d2296733f781b8bd71a1d3f53a37351e06cdb5))

## [0.73.0](https://github.com/MustardSeedNetworks/roots/compare/v0.72.1...v0.73.0) (2026-12-22)


### Features

* **securedir:** replace a file with a private one ([#684](https://github.com/MustardSeedNetworks/roots/issues/684)) ([3654240](https://github.com/MustardSeedNetworks/roots/commit/3654240c2dc6ceabaab8525c5ac67e5ae373d7ff))

## [0.72.1](https://github.com/MustardSeedNetworks/roots/compare/v0.72.0...v0.72.1) (2026-12-22)


### Bug Fixes

* **securedir:** leave the service its files after an administrator's command ([#682](https://github.com/MustardSeedNetworks/roots/issues/682)) ([640e004](https://github.com/MustardSeedNetworks/roots/commit/640e004a3532b7bd831897539ffa5b3d304e145d))
* **truststore:** keep install-ca going when an old root cannot be removed ([#680](https://github.com/MustardSeedNetworks/roots/issues/680)) ([b61336b](https://github.com/MustardSeedNetworks/roots/commit/b61336b1e141544a7bd992d65d69d71a2250192d))

## [0.72.0](https://github.com/MustardSeedNetworks/roots/compare/v0.71.2...v0.72.0) (2026-12-22)


### Features

* **securedir:** create a private file in any directory ([#674](https://github.com/MustardSeedNetworks/roots/issues/674)) ([a13d0a3](https://github.com/MustardSeedNetworks/roots/commit/a13d0a3c9fd6b29984e7cd36cb16253830928bad))

## [0.71.2](https://github.com/MustardSeedNetworks/roots/compare/v0.71.1...v0.71.2) (2026-12-22)


### Bug Fixes

* **update:** keep the Windows service's environment across an update ([#672](https://github.com/MustardSeedNetworks/roots/issues/672)) ([54c1d2f](https://github.com/MustardSeedNetworks/roots/commit/54c1d2f34e9a3dd13b708c1617b47e60d0d8e1b1))

## [0.71.1](https://github.com/MustardSeedNetworks/roots/compare/v0.71.0...v0.71.1) (2026-12-22)


### Miscellaneous

* **deps:** update mustardseednetworks/.github action to v1.31.1 ([#658](https://github.com/MustardSeedNetworks/roots/issues/658)) ([01c197f](https://github.com/MustardSeedNetworks/roots/commit/01c197f718135496d49e3e153b94040b1e0420e0))

## [0.71.0](https://github.com/MustardSeedNetworks/roots/compare/v0.70.0...v0.71.0) (2026-12-22)


### Features

* **redact:** take URLs apart in Redactor.JSON ([#655](https://github.com/MustardSeedNetworks/roots/issues/655)) ([7802142](https://github.com/MustardSeedNetworks/roots/commit/780214224c40a328869945307a2dc6598165275d))
* **update:** install the release's MSI on Windows ([#657](https://github.com/MustardSeedNetworks/roots/issues/657)) ([71c854b](https://github.com/MustardSeedNetworks/roots/commit/71c854b5fd53306eb730a5899bed405255004866))


### Bug Fixes

* **update:** keep the Windows staging and rollback trees private ([#649](https://github.com/MustardSeedNetworks/roots/issues/649)) ([82c1f9d](https://github.com/MustardSeedNetworks/roots/commit/82c1f9d0f42ef41efcba2c8c4b365a7d06238509)), closes [#524](https://github.com/MustardSeedNetworks/roots/issues/524)


### Continuous Integration

* call the fleet's shared security gate and workflow lint ([#651](https://github.com/MustardSeedNetworks/roots/issues/651)) ([aa42036](https://github.com/MustardSeedNetworks/roots/commit/aa4203647104e4ab690065fffef102d704f89e52))


### Miscellaneous

* **deps:** update mustardseednetworks/.github action to v1.29.0 ([#652](https://github.com/MustardSeedNetworks/roots/issues/652)) ([b6360d9](https://github.com/MustardSeedNetworks/roots/commit/b6360d93a49f00cc0a7eac411a0c4cbe0f5bb003))

## [0.70.0](https://github.com/MustardSeedNetworks/roots/compare/v0.69.1...v0.70.0) (2026-12-22)


### ⚠ BREAKING CHANGES

* **setupcode:** issue a code without a restart once the directory is repaired (FR-F6) ([#646](https://github.com/MustardSeedNetworks/roots/issues/646))
* **update:** update.SaveRequest refuses a Request without a Trigger. Set TriggerRequest on an administrator's request, and save the request that was read when raising a waiting one again.

### Features

* **setupcode:** issue a code without a restart once the directory is repaired (FR-F6) ([#646](https://github.com/MustardSeedNetworks/roots/issues/646)) ([3282a01](https://github.com/MustardSeedNetworks/roots/commit/3282a01cf199e80c0b3307cca9e6c5b68367167d))


### Bug Fixes

* **update:** keep a blocked scheduled install automatic ([#644](https://github.com/MustardSeedNetworks/roots/issues/644)) ([800e836](https://github.com/MustardSeedNetworks/roots/commit/800e8365278655b8721d9ebc2e31251c61ec2199)), closes [#642](https://github.com/MustardSeedNetworks/roots/issues/642)


### Continuous Integration

* **workflows:** call the fleet's shared codeql, scorecard, link check, label sync and PR hygiene ([#637](https://github.com/MustardSeedNetworks/roots/issues/637)) ([94fad1b](https://github.com/MustardSeedNetworks/roots/commit/94fad1be1b6c038ec9aff31b84383bace9daed35))


### Miscellaneous

* **deps:** update mustardseednetworks/.github action to v1.27.1 ([#643](https://github.com/MustardSeedNetworks/roots/issues/643)) ([fc925de](https://github.com/MustardSeedNetworks/roots/commit/fc925de8cf5fa17f34b018a86d915210b062c9aa))
* **deps:** update mustardseednetworks/.github action to v1.28.0 ([#648](https://github.com/MustardSeedNetworks/roots/issues/648)) ([f0e61a3](https://github.com/MustardSeedNetworks/roots/commit/f0e61a3e9c30b24be944cf718295a4f7a16f0464))

## [0.69.1](https://github.com/MustardSeedNetworks/roots/compare/v0.69.0...v0.69.1) (2026-12-22)


### Miscellaneous

* **deps:** update mustardseednetworks/.github action to v1.27.0 ([#638](https://github.com/MustardSeedNetworks/roots/issues/638)) ([03fcdef](https://github.com/MustardSeedNetworks/roots/commit/03fcdef949104a9f6f94ee31e20d993db74399c0))

## [0.69.0](https://github.com/MustardSeedNetworks/roots/compare/v0.68.0...v0.69.0) (2026-12-22)


### Features

* **update:** keep a scheduled install that a run blocked (F-105) ([#634](https://github.com/MustardSeedNetworks/roots/issues/634)) ([f205461](https://github.com/MustardSeedNetworks/roots/commit/f2054612e82aa414ce931fc31e2e6ffcc358dd94)), closes [#633](https://github.com/MustardSeedNetworks/roots/issues/633)


### Miscellaneous

* **deps:** update mustardseednetworks/.github action to v1.25.0 ([#629](https://github.com/MustardSeedNetworks/roots/issues/629)) ([9ef5783](https://github.com/MustardSeedNetworks/roots/commit/9ef57836856338415769be66141464e9c970c929))

## [0.68.0](https://github.com/MustardSeedNetworks/roots/compare/v0.67.0...v0.68.0) (2026-12-21)


### Features

* **passkey:** add passkeytest, a soft WebAuthn authenticator (F-104) ([#632](https://github.com/MustardSeedNetworks/roots/issues/632)) ([2aec2fe](https://github.com/MustardSeedNetworks/roots/commit/2aec2fec4846da574302a85ff0e5cf2bc03c75dd))


### Miscellaneous

* release main ([#625](https://github.com/MustardSeedNetworks/roots/issues/625)) ([bc4e7e4](https://github.com/MustardSeedNetworks/roots/commit/bc4e7e4018c65768a2d159306e9ac47e8fdf167f))

## [0.67.0](https://github.com/MustardSeedNetworks/roots/compare/v0.66.0...v0.67.0) (2026-12-21)


### ⚠ BREAKING CHANGES

* **license:** NewManagerWithDir takes a fourth securedir.Options argument and requires an absolute configDir. State in a directory that is group- or world-writable, owned by an untrusted account, or reached through an untrusted link now loads as StatusUnreadable. NewManager returns an error instead of using /tmp when the home directory cannot be found.
* **httpserver:** Listen returns *httpserver.Listener instead of net.Listener, and FingerprintCache is removed: its premise (no rotation under a running listener) no longer holds. Use Listener.Fingerprint for /__version.

### Features

* **authlog:** log second-factor changes and password changes (F-100) ([#606](https://github.com/MustardSeedNetworks/roots/issues/606)) ([28fd782](https://github.com/MustardSeedNetworks/roots/commit/28fd782244924525403e4cd96c68355c893ac819))
* **fleet:** add Launch for the products' open verbs ([#603](https://github.com/MustardSeedNetworks/roots/issues/603)) ([565bb1a](https://github.com/MustardSeedNetworks/roots/commit/565bb1aec3aa5006040920ab3fccfa82a241ee3d))
* **httpserver:** pin a daemon by its leaf certificate fingerprint (F-99) ([#595](https://github.com/MustardSeedNetworks/roots/issues/595)) ([6d08cd6](https://github.com/MustardSeedNetworks/roots/commit/6d08cd6eac6091affacd3d4721e064442d03d59b))
* **httpserver:** reload the TLS certificate without a restart ([#590](https://github.com/MustardSeedNetworks/roots/issues/590)) ([353b038](https://github.com/MustardSeedNetworks/roots/commit/353b03816c7e6de4a13fd20a0cffd57f8ff0d190))
* **redact:** add Redactor.JSON for support bundles ([#605](https://github.com/MustardSeedNetworks/roots/issues/605)) ([7c86a45](https://github.com/MustardSeedNetworks/roots/commit/7c86a457ce8eab4a04a7392d590a83cec2a3abb9))
* **update:** share the update verb as update.CLI ([#600](https://github.com/MustardSeedNetworks/roots/issues/600)) ([94a04b7](https://github.com/MustardSeedNetworks/roots/commit/94a04b71e119eb26756d2c2c47f3667c4cb9b54b))


### Bug Fixes

* **license:** keep activation state in a securedir-checked directory ([#597](https://github.com/MustardSeedNetworks/roots/issues/597)) ([b0f9d59](https://github.com/MustardSeedNetworks/roots/commit/b0f9d59fc525a4d4c93f6b13b7b2f25e23c76a8a))
* **ui:** move focus to a step heading in the commit that shows it ([#594](https://github.com/MustardSeedNetworks/roots/issues/594)) ([731786e](https://github.com/MustardSeedNetworks/roots/commit/731786ec0158c9fc21fef5aa8628cc5babb2b68f))


### Continuous Integration

* golangci-lint v2.16.0 ([#616](https://github.com/MustardSeedNetworks/roots/issues/616)) ([dfd54c2](https://github.com/MustardSeedNetworks/roots/commit/dfd54c2c2c267e944b7326f668b334cb1a24cc13))
* lint the darwin and Windows trees and stop stale release PRs (G-68, G-69) ([#596](https://github.com/MustardSeedNetworks/roots/issues/596)) ([c2c5384](https://github.com/MustardSeedNetworks/roots/commit/c2c5384ec16e0469a2e0e8097a30e9b763a2ab34))


### Miscellaneous

* release main ([#591](https://github.com/MustardSeedNetworks/roots/issues/591)) ([622764c](https://github.com/MustardSeedNetworks/roots/commit/622764c72bcc1e4dd7b47b8ed8cabdee7203359d))

## [0.66.0](https://github.com/MustardSeedNetworks/roots/compare/v0.65.3...v0.66.0) (2026-12-21)


### ⚠ BREAKING CHANGES

* **passkey:** totp.Authenticator.BeginEnrolment and ConfirmEnrolment take the session ID of the browser session doing the enrolment.

### Features

* **passkey:** account passkeys and browser-bound ceremonies (F-91) ([#584](https://github.com/MustardSeedNetworks/roots/issues/584)) ([8beec38](https://github.com/MustardSeedNetworks/roots/commit/8beec38b0c8002933b6b6a53e8ac28d5517adaac))

## [0.65.3](https://github.com/MustardSeedNetworks/roots/compare/v0.65.2...v0.65.3) (2026-12-21)


### Features

* **passwordchange:** add a shared password change (F-96) ([#583](https://github.com/MustardSeedNetworks/roots/issues/583)) ([747468e](https://github.com/MustardSeedNetworks/roots/commit/747468e154ae635b775a0f85db59e465dc9bfc2d))


### Bug Fixes

* **deps:** update frontend dependencies ([#573](https://github.com/MustardSeedNetworks/roots/issues/573)) ([156391e](https://github.com/MustardSeedNetworks/roots/commit/156391e5bdc6ad355979ea075a74354d0f7883b7))
* **securedir:** let an elevated console verify a key kept from admins ([#567](https://github.com/MustardSeedNetworks/roots/issues/567)) ([61709e7](https://github.com/MustardSeedNetworks/roots/commit/61709e736d5feebaca6473ffadb87319bdbb1442))


### Miscellaneous

* **deps:** update dependency zizmor to v1.33.1 ([#576](https://github.com/MustardSeedNetworks/roots/issues/576)) ([dc1a9ba](https://github.com/MustardSeedNetworks/roots/commit/dc1a9baabab2aa11832a90c3d94c3cd3c279c1d0))

## [0.65.2](https://github.com/MustardSeedNetworks/roots/compare/v0.65.1...v0.65.2) (2026-12-21)


### Bug Fixes

* **deps:** update go dependencies ([#577](https://github.com/MustardSeedNetworks/roots/issues/577)) ([0ec267a](https://github.com/MustardSeedNetworks/roots/commit/0ec267a9a376bd6b68364f28d40a10c8b34c9506))
* **truststore:** run system tools by absolute path, without pwsh 7's PSModulePath (F-94) ([#566](https://github.com/MustardSeedNetworks/roots/issues/566)) ([fe77353](https://github.com/MustardSeedNetworks/roots/commit/fe77353ec3dea7c0e1b7462166fc341641b850cf))

## [0.65.1](https://github.com/MustardSeedNetworks/roots/compare/v0.65.0...v0.65.1) (2026-12-21)


### Continuous Integration

* scan for secrets with the fleet's reusable gitleaks workflow ([#560](https://github.com/MustardSeedNetworks/roots/issues/560)) ([e565b05](https://github.com/MustardSeedNetworks/roots/commit/e565b05c621201b7d8775d700fc98341e8ce56f3))


### Miscellaneous

* **deps:** update github actions ([#571](https://github.com/MustardSeedNetworks/roots/issues/571)) ([19ee7db](https://github.com/MustardSeedNetworks/roots/commit/19ee7dbd64287e241af1a28da61107b919e67915))
* **deps:** update mustardseednetworks/.github action to v1.22.0 ([#561](https://github.com/MustardSeedNetworks/roots/issues/561)) ([11378e5](https://github.com/MustardSeedNetworks/roots/commit/11378e56b9a8a246b858cd7061faf25782430338))
* **deps:** update pre-commit hooks ([#572](https://github.com/MustardSeedNetworks/roots/issues/572)) ([a62e83c](https://github.com/MustardSeedNetworks/roots/commit/a62e83c37ec1d00f93b7b93a4d3ab4b57d9b1cd8))
* release main ([#556](https://github.com/MustardSeedNetworks/roots/issues/556)) ([bd29514](https://github.com/MustardSeedNetworks/roots/commit/bd29514217d3765d146d4bcb379213ac9d38fa8a))

## [0.65.0](https://github.com/MustardSeedNetworks/roots/compare/v0.64.1...v0.65.0) (2026-12-21)


### Features

* **auth-ui:** passkey recovery page, setup-code copy, readiness procedures (F-84, F-86-F-88) ([#555](https://github.com/MustardSeedNetworks/roots/issues/555)) ([38707f2](https://github.com/MustardSeedNetworks/roots/commit/38707f2e10368fa2edc1f2c5e64bbf5f3a726818))


### Miscellaneous

* **deps:** update mustardseednetworks/.github action to v1.21.0 ([#553](https://github.com/MustardSeedNetworks/roots/issues/553)) ([7d0ce39](https://github.com/MustardSeedNetworks/roots/commit/7d0ce391a391b86f82d3fbfb823f72206a6bb02e))
* release main ([#551](https://github.com/MustardSeedNetworks/roots/issues/551)) ([adef368](https://github.com/MustardSeedNetworks/roots/commit/adef36884bacdb0da5e492ea4e9d176d43d98efb))

## [0.64.1](https://github.com/MustardSeedNetworks/roots/compare/v0.64.0...v0.64.1) (2026-12-20)


### Bug Fixes

* **update:** keep the installer's automatic mode when setup says on ([#545](https://github.com/MustardSeedNetworks/roots/issues/545)) ([6b16cfa](https://github.com/MustardSeedNetworks/roots/commit/6b16cfafc1e1428962fb508f4053484e2084b62c))

## [0.64.0](https://github.com/MustardSeedNetworks/roots/compare/v0.63.0...v0.64.0) (2026-12-20)


### Features

* **httpserver:** start and drain the server the listener serves (F-45) ([#541](https://github.com/MustardSeedNetworks/roots/issues/541)) ([7737656](https://github.com/MustardSeedNetworks/roots/commit/773765603ddf2137a56189c40d464b30246fd1f2))
* **truststore:** let a product supply the vetted certificate to install-ca ([#530](https://github.com/MustardSeedNetworks/roots/issues/530)) ([e935a5a](https://github.com/MustardSeedNetworks/roots/commit/e935a5aa907897d56bd4c40f3cee68911e9ef002)), closes [#528](https://github.com/MustardSeedNetworks/roots/issues/528)


### Bug Fixes

* **redact:** leave nested YAML blocks and two diagnostic keys intact ([#529](https://github.com/MustardSeedNetworks/roots/issues/529)) ([7c21c98](https://github.com/MustardSeedNetworks/roots/commit/7c21c982ebbb65dc0c75f11b5d8b018ea4472554)), closes [#527](https://github.com/MustardSeedNetworks/roots/issues/527)
* **update:** compare versions before taking the run lock ([#543](https://github.com/MustardSeedNetworks/roots/issues/543)) ([a6a7e60](https://github.com/MustardSeedNetworks/roots/commit/a6a7e609dcd42bf521cd7a824b50d9d8cdd41178))


### Miscellaneous

* release main ([#538](https://github.com/MustardSeedNetworks/roots/issues/538)) ([ee2bab4](https://github.com/MustardSeedNetworks/roots/commit/ee2bab43ef548ce29b2e5e62fc2d2ce613a63443))

## [0.63.0](https://github.com/MustardSeedNetworks/roots/compare/v0.62.0...v0.63.0) (2026-12-20)


### ⚠ BREAKING CHANGES

* **update:** update.Settings{Check, Automatic} is replaced by Settings{Mode}; Settings.Automatic is now a method. A missing settings file now means checking on. setupcode.CompleteRequest requires updates.

### Features

* **recovery:** reset a forgotten password with a passkey (FR-F5) ([#515](https://github.com/MustardSeedNetworks/roots/issues/515)) ([5fba862](https://github.com/MustardSeedNetworks/roots/commit/5fba8626faa95231d42f9b1612bb1ab0bb3fdd0d))
* **securedir:** trust named unix accounts beside root (ExtraTrustedUIDs) ([#534](https://github.com/MustardSeedNetworks/roots/issues/534)) ([a9ef230](https://github.com/MustardSeedNetworks/roots/commit/a9ef23077e73028ad6e2e7c335cf2210829e96d0))
* **update:** updates on by default, changelog and operator rollback (FR-F4) ([#520](https://github.com/MustardSeedNetworks/roots/issues/520)) ([cf4b79e](https://github.com/MustardSeedNetworks/roots/commit/cf4b79e781de14ea220383c24ad2f55cfa3e3ed3))


### Continuous Integration

* run banned-vocabulary through the shared repo-checks action ([#517](https://github.com/MustardSeedNetworks/roots/issues/517)) ([e69e35d](https://github.com/MustardSeedNetworks/roots/commit/e69e35dbf45466a45ca9d661337177b91690352d))


### Miscellaneous

* **deps:** update mustardseednetworks/.github action to v1.19.11 ([#532](https://github.com/MustardSeedNetworks/roots/issues/532)) ([cf0b491](https://github.com/MustardSeedNetworks/roots/commit/cf0b491881e07c04cc25f4459ac5f6f1895a94f1))

## [0.62.0](https://github.com/MustardSeedNetworks/roots/compare/v0.61.1...v0.62.0) (2026-12-20)


### Features

* add the installer side of first run (setupcode.CLI, openurl, install-ca --wait) ([#521](https://github.com/MustardSeedNetworks/roots/issues/521)) ([ad7cdad](https://github.com/MustardSeedNetworks/roots/commit/ad7cdad5a2da7d7e0aaa9e89b20170832d5341e7))
* **fleet:** product identity and verified sibling probe; openurl for desktop users (LS-F1) ([#512](https://github.com/MustardSeedNetworks/roots/issues/512)) ([b8fb102](https://github.com/MustardSeedNetworks/roots/commit/b8fb10227ddaea3b621cb9bf9e85ab072da343c7))
* **fleet:** sibling discovery and the siblings route (SW-F1) ([#531](https://github.com/MustardSeedNetworks/roots/issues/531)) ([3a4e813](https://github.com/MustardSeedNetworks/roots/commit/3a4e813cff00e5ecab67895cf8205ffff95e888b))


### Documentation

* name all four products and state roots' status in the README ([#523](https://github.com/MustardSeedNetworks/roots/issues/523)) ([8d8af7e](https://github.com/MustardSeedNetworks/roots/commit/8d8af7e4a4689cc1db569c3ba6fab97abb6a7cba))

## [0.61.1](https://github.com/MustardSeedNetworks/roots/compare/v0.61.0...v0.61.1) (2026-12-20)


### Continuous Integration

* adopt shared setup composites and repo-check tools ([#507](https://github.com/MustardSeedNetworks/roots/issues/507)) ([9321b73](https://github.com/MustardSeedNetworks/roots/commit/9321b73407a84872fd5c6330c6f6f60eba2a85ff))


### Miscellaneous

* **deps:** update mustardseednetworks/.github action to v1.19.8 ([#503](https://github.com/MustardSeedNetworks/roots/issues/503)) ([3e2ffd6](https://github.com/MustardSeedNetworks/roots/commit/3e2ffd673e155dd87153a1dfbd57a16ca2c5dd6b))

## [0.61.0](https://github.com/MustardSeedNetworks/roots/compare/v0.60.0...v0.61.0) (2026-12-19)


### Features

* add the shared APIs the products still hand-roll ([#504](https://github.com/MustardSeedNetworks/roots/issues/504)) ([7fc8f1b](https://github.com/MustardSeedNetworks/roots/commit/7fc8f1b436ca717f8cfb53cff53298b24fa0e07e))

## [0.60.0](https://github.com/MustardSeedNetworks/roots/compare/v0.59.1...v0.60.0) (2026-12-19)


### ⚠ BREAKING CHANGES

* update.Checker drops Client for Transport and requires SetupComplete (nil keeps it from ever calling out); update.Due takes a setup predicate.

### Features

* first-run link, host readiness and the callout gate (FR-F1) ([#498](https://github.com/MustardSeedNetworks/roots/issues/498)) ([f129fff](https://github.com/MustardSeedNetworks/roots/commit/f129fff9678f88b33058534c3286474db5561206))

## [0.59.1](https://github.com/MustardSeedNetworks/roots/compare/v0.59.0...v0.59.1) (2026-12-19)


### Continuous Integration

* point the release workflows and configs at the roots repository ([#495](https://github.com/MustardSeedNetworks/roots/issues/495)) ([a2966c6](https://github.com/MustardSeedNetworks/roots/commit/a2966c686020c55d5b6696c855ca1228faa00e4d)), closes [#492](https://github.com/MustardSeedNetworks/roots/issues/492)


### Miscellaneous

* **deps:** update mustardseednetworks/.github action to v1.19.5 ([#497](https://github.com/MustardSeedNetworks/roots/issues/497)) ([8157d5b](https://github.com/MustardSeedNetworks/roots/commit/8157d5ba736428f8e51fa4f41bea10546295fcb2))

## [0.59.0](https://github.com/MustardSeedNetworks/roots/compare/v0.58.0...v0.59.0) (2026-12-18)


### Features

* rename the module to github.com/MustardSeedNetworks/roots ([#493](https://github.com/MustardSeedNetworks/roots/issues/493)) ([7b8cdb4](https://github.com/MustardSeedNetworks/roots/commit/7b8cdb4f978bb729725bdddc07819d42b4826cf3)), closes [#492](https://github.com/MustardSeedNetworks/roots/issues/492)

## [0.58.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.57.1...v0.58.0) (2026-12-18)


### Features

* **setupcode:** shared 503 when the setup code cannot be written ([#487](https://github.com/MustardSeedNetworks/foundation/issues/487)) ([a3600aa](https://github.com/MustardSeedNetworks/foundation/commit/a3600aa2dc30dc513df30949a0e7d41ceb1235b1))


### Continuous Integration

* pin every .github ref to the v1.19.2 release ([#490](https://github.com/MustardSeedNetworks/foundation/issues/490)) ([ba1c435](https://github.com/MustardSeedNetworks/foundation/commit/ba1c435ae678606d78f4981f35e73ced249ac2b6))


### Miscellaneous

* **deps:** update mustardseednetworks/.github action to v1.19.4 ([#491](https://github.com/MustardSeedNetworks/foundation/issues/491)) ([6529e72](https://github.com/MustardSeedNetworks/foundation/commit/6529e7226ab079f6b26f5dda4c3b24dabb1f0bf3))

## [0.57.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.57.0...v0.57.1) (2026-12-17)


### Bug Fixes

* **ui-shared:** ship dist compiled by the React Compiler ([#485](https://github.com/MustardSeedNetworks/foundation/issues/485)) ([0a9a234](https://github.com/MustardSeedNetworks/foundation/commit/0a9a2345dea5d2dd9e905967b1ed68c14f3d44f8)), closes [#484](https://github.com/MustardSeedNetworks/foundation/issues/484)

## [0.57.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.56.0...v0.57.0) (2026-12-17)


### Features

* **ui-shared:** ship the shared page components as a package ([#482](https://github.com/MustardSeedNetworks/foundation/issues/482)) ([7bd77da](https://github.com/MustardSeedNetworks/foundation/commit/7bd77da807d0becb44374a81c0aa29744258d932)), closes [#481](https://github.com/MustardSeedNetworks/foundation/issues/481)

## [0.56.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.55.0...v0.56.0) (2026-12-17)


### Features

* **setupcode,recovery:** one first-run and recovery wire contract ([#479](https://github.com/MustardSeedNetworks/foundation/issues/479)) ([fb77c6d](https://github.com/MustardSeedNetworks/foundation/commit/fb77c6dc7fa8271867e26cbd33c1e8555ae3c4a1))


### Continuous Integration

* drop Semgrep and document the same-day release override ([#476](https://github.com/MustardSeedNetworks/foundation/issues/476)) ([1cacdd0](https://github.com/MustardSeedNetworks/foundation/commit/1cacdd0ddb1139e2ade9c5c38dc916b805e9ce80)), closes [#475](https://github.com/MustardSeedNetworks/foundation/issues/475)

## [0.55.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.54.0...v0.55.0) (2026-12-17)


### Features

* **dot11:** shared radiotap, 802.11 frame and element decode (F-38 part 1) ([#469](https://github.com/MustardSeedNetworks/foundation/issues/469)) ([ee4cd15](https://github.com/MustardSeedNetworks/foundation/commit/ee4cd15ec8899e6f9c8955430504e85810665cd4))
* **httpserver:** cover a specific bind address in the self-signed certificate ([#473](https://github.com/MustardSeedNetworks/foundation/issues/473)) ([0974aac](https://github.com/MustardSeedNetworks/foundation/commit/0974aac50a5b6aaf3aed957248b97e60e36a365c))
* **nl80211:** shared Linux Wi-Fi scan over nl80211 (F-38 part 2) ([#471](https://github.com/MustardSeedNetworks/foundation/issues/471)) ([c532d7f](https://github.com/MustardSeedNetworks/foundation/commit/c532d7fd8c1a377ea6293bac386913674a20600b))


### Bug Fixes

* **passkey:** exclude enrolled credentials when registration begins ([#472](https://github.com/MustardSeedNetworks/foundation/issues/472)) ([0600eb2](https://github.com/MustardSeedNetworks/foundation/commit/0600eb28ecb50ab6b100b341292cbb90d8e377db))


### Miscellaneous

* **deps:** update crazy-max/ghaction-github-labeler to v7 ([#474](https://github.com/MustardSeedNetworks/foundation/issues/474)) ([35c7b11](https://github.com/MustardSeedNetworks/foundation/commit/35c7b11a5c3ba94c22655c4e15964c0496dad69e))

## [0.54.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.53.0...v0.54.0) (2026-12-16)


### ⚠ BREAKING CHANGES

* **route,apierr,openapi:** openapi.Options.ErrorSchema is removed; delete the product's errorschema.go. csrf exports HeaderName.

### Features

* **atomicfile:** atomic durable file write outside a private dir ([#461](https://github.com/MustardSeedNetworks/foundation/issues/461)) ([ad7aa66](https://github.com/MustardSeedNetworks/foundation/commit/ad7aa66fbc72f3c2490c7f4675610de4c96b8c4b)), closes [#460](https://github.com/MustardSeedNetworks/foundation/issues/460)
* **passwordpolicy:** HIBP k-anonymity BreachChecker ([#458](https://github.com/MustardSeedNetworks/foundation/issues/458)) ([8deea5d](https://github.com/MustardSeedNetworks/foundation/commit/8deea5db6eed76335a153ef7604438c221257e5e)), closes [#457](https://github.com/MustardSeedNetworks/foundation/issues/457)
* **route,apierr,openapi:** shared security headers, CORS guard, strict JSON decode and error schema ([#456](https://github.com/MustardSeedNetworks/foundation/issues/456)) ([cb9aa5e](https://github.com/MustardSeedNetworks/foundation/commit/cb9aa5e48e8ca05e1a67c39d466f07cc61eda910)), closes [#455](https://github.com/MustardSeedNetworks/foundation/issues/455)
* **supportbundle:** shared backup archive, bundle and restore ([#465](https://github.com/MustardSeedNetworks/foundation/issues/465)) ([45429ae](https://github.com/MustardSeedNetworks/foundation/commit/45429aec73c1b5c3f383afebe132a11d0197b05a))
* **truststore:** shared install-ca CLI runner ([#452](https://github.com/MustardSeedNetworks/foundation/issues/452)) ([35f0adb](https://github.com/MustardSeedNetworks/foundation/commit/35f0adb5a9e0d47f2a18a038265302164db2bb32)), closes [#451](https://github.com/MustardSeedNetworks/foundation/issues/451)
* **winservice:** shared Windows service host ([#454](https://github.com/MustardSeedNetworks/foundation/issues/454)) ([4ebb560](https://github.com/MustardSeedNetworks/foundation/commit/4ebb560baf7e41b9f679c3fd0c81951761c660c1)), closes [#453](https://github.com/MustardSeedNetworks/foundation/issues/453)


### Bug Fixes

* **winservice:** wait for the service to be gone after Uninstall ([#467](https://github.com/MustardSeedNetworks/foundation/issues/467)) ([2cac290](https://github.com/MustardSeedNetworks/foundation/commit/2cac2909b7f04c871e41a86dd2fcb55aa12bee00)), closes [#466](https://github.com/MustardSeedNetworks/foundation/issues/466)

## [0.53.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.52.0...v0.53.0) (2026-12-16)


### ⚠ BREAKING CHANGES

* **session,totp:** session.Config.Epoch is func(account string) uint64. Single-account products pass a closure that ignores the name.

### Features

* **session,totp:** per-account sessions and TOTP replay guard ([#446](https://github.com/MustardSeedNetworks/foundation/issues/446)) ([eff6030](https://github.com/MustardSeedNetworks/foundation/commit/eff60309919d87aaeb22427dcc3718adfdc820da))
* **topology-map:** shared topology map package in ui/ ([#449](https://github.com/MustardSeedNetworks/foundation/issues/449)) ([a21a1f9](https://github.com/MustardSeedNetworks/foundation/commit/a21a1f9e7e1273582fdf09f746e0dd5028b83d1a))


### Bug Fixes

* **totp:** refuse an empty secret in Verifier ([#448](https://github.com/MustardSeedNetworks/foundation/issues/448)) ([d8b4390](https://github.com/MustardSeedNetworks/foundation/commit/d8b4390d0f13e62d22bc265377d59305338d5a54))
* **update:** take a request under the run lock, refuse a linked data directory ([#443](https://github.com/MustardSeedNetworks/foundation/issues/443)) ([192f8a3](https://github.com/MustardSeedNetworks/foundation/commit/192f8a388328fa848220746ae9d576daa092ad55)), closes [#442](https://github.com/MustardSeedNetworks/foundation/issues/442)


### Continuous Integration

* pin every .github ref to the v1.16.1 release ([#433](https://github.com/MustardSeedNetworks/foundation/issues/433)) ([f5a6451](https://github.com/MustardSeedNetworks/foundation/commit/f5a6451a3dc8f51f5e75cf9e558c3ebb83a2059e))

## [0.52.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.51.5...v0.52.0) (2026-12-16)


### Features

* **oidc:** re-authenticate a signed-in user with prompt=login and max_age ([#439](https://github.com/MustardSeedNetworks/foundation/issues/439)) ([c38a4fa](https://github.com/MustardSeedNetworks/foundation/commit/c38a4facfd41b6c96825f8fcd699f744865058de))
* **update:** one in-place update mechanism for every product ([#412](https://github.com/MustardSeedNetworks/foundation/issues/412)) ([765d532](https://github.com/MustardSeedNetworks/foundation/commit/765d53226a488ba676e1388109ad694730a6558e))


### Bug Fixes

* **update:** automatic install needs checking, and two unattended-run fixes ([#441](https://github.com/MustardSeedNetworks/foundation/issues/441)) ([99181f1](https://github.com/MustardSeedNetworks/foundation/commit/99181f16fa9b56bd035c36eafa53b6fef45daa4a))


### Continuous Integration

* **release:** release at most once a day and skip CodeQL on release PRs ([#437](https://github.com/MustardSeedNetworks/foundation/issues/437)) ([8ee0c3d](https://github.com/MustardSeedNetworks/foundation/commit/8ee0c3dc115b8edf81a07a49e062a95e7455298a))

## [0.51.5](https://github.com/MustardSeedNetworks/foundation/compare/v0.51.4...v0.51.5) (2026-12-15)


### Continuous Integration

* **node:** install the npm that packageManager pins ([#426](https://github.com/MustardSeedNetworks/foundation/issues/426)) ([baaaee8](https://github.com/MustardSeedNetworks/foundation/commit/baaaee84db8e2633e031b657e2a0188dcc260b67)), closes [#425](https://github.com/MustardSeedNetworks/foundation/issues/425)

## [0.51.4](https://github.com/MustardSeedNetworks/foundation/compare/v0.51.3...v0.51.4) (2026-12-15)


### Miscellaneous

* **hooks:** add pre-commit with a commit/push stage split ([#431](https://github.com/MustardSeedNetworks/foundation/issues/431)) ([427d5dc](https://github.com/MustardSeedNetworks/foundation/commit/427d5dc7ca3e9aeedab102eb14a016f8f2d092a3)), closes [#430](https://github.com/MustardSeedNetworks/foundation/issues/430)

## [0.51.3](https://github.com/MustardSeedNetworks/foundation/compare/v0.51.2...v0.51.3) (2026-12-15)


### Tests

* **recovery:** run the expiry test on a synctest clock ([#422](https://github.com/MustardSeedNetworks/foundation/issues/422)) ([2b780be](https://github.com/MustardSeedNetworks/foundation/commit/2b780beb68a848adecea69a512e9dd6bd21c1790)), closes [#421](https://github.com/MustardSeedNetworks/foundation/issues/421)

## [0.51.2](https://github.com/MustardSeedNetworks/foundation/compare/v0.51.1...v0.51.2) (2026-12-15)


### Miscellaneous

* release main ([#427](https://github.com/MustardSeedNetworks/foundation/issues/427)) ([879fad2](https://github.com/MustardSeedNetworks/foundation/commit/879fad287656141ab072e383d517acc069a6586b))

## [0.51.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.51.0...v0.51.1) (2026-12-15)


### Bug Fixes

* **ci:** rebase majors only on conflict ([#418](https://github.com/MustardSeedNetworks/foundation/issues/418)) ([7452240](https://github.com/MustardSeedNetworks/foundation/commit/7452240102d60ddd5221be917fbd8f83891d5b89))

## [0.51.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.50.1...v0.51.0) (2026-12-15)


### Features

* **ifpolicy:** shared host-interface approval policy ([#420](https://github.com/MustardSeedNetworks/foundation/issues/420)) ([37f7d8b](https://github.com/MustardSeedNetworks/foundation/commit/37f7d8b69511f3de8c1f3af3cc7cfd0439b9c1cc))

## [0.50.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.50.0...v0.50.1) (2026-12-15)


### Bug Fixes

* **deps:** update module go.yaml.in/yaml/v3 to v4 ([#208](https://github.com/MustardSeedNetworks/foundation/issues/208)) ([4c72c42](https://github.com/MustardSeedNetworks/foundation/commit/4c72c42aae81ab51dd52ab9129505478d292eb97))

## [0.50.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.49.0...v0.50.0) (2026-12-14)


### Features

* **stepup:** let a product check the step-up password itself ([#414](https://github.com/MustardSeedNetworks/foundation/issues/414)) ([c689a4e](https://github.com/MustardSeedNetworks/foundation/commit/c689a4e3bdc3d9cf7dfdf5ab32132225f982200b)), closes [#413](https://github.com/MustardSeedNetworks/foundation/issues/413)

## [0.49.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.48.0...v0.49.0) (2026-12-14)


### Features

* **credstore:** one username rule for first-run setup ([#409](https://github.com/MustardSeedNetworks/foundation/issues/409)) ([1a2bbf5](https://github.com/MustardSeedNetworks/foundation/commit/1a2bbf51a54e6c4ebd6f8d02453954a78b6fdd27))

## [0.48.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.47.0...v0.48.0) (2026-12-14)


### Features

* **oidc:** openid connect relying party for product sign-in ([#404](https://github.com/MustardSeedNetworks/foundation/issues/404)) ([639bef6](https://github.com/MustardSeedNetworks/foundation/commit/639bef6ffce82e3cc8c4d9032b967569793c2df4))

## [0.47.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.46.0...v0.47.0) (2026-12-14)


### Features

* **securedir:** one host-step shape for setup and recovery pages ([#403](https://github.com/MustardSeedNetworks/foundation/issues/403)) ([265fc26](https://github.com/MustardSeedNetworks/foundation/commit/265fc26e7bed2a95d482e9c7ccf23103b5e7833e)), closes [#402](https://github.com/MustardSeedNetworks/foundation/issues/402)

## [0.46.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.45.0...v0.46.0) (2026-12-14)


### Features

* **reexec:** restart loop, startedAt contract and the browser's wait ([#400](https://github.com/MustardSeedNetworks/foundation/issues/400)) ([03b6e25](https://github.com/MustardSeedNetworks/foundation/commit/03b6e25187441853e9504de622375653650ccff5))

## [0.45.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.44.0...v0.45.0) (2026-12-14)


### Features

* **truststore:** one certificate-trust download for every product ([#397](https://github.com/MustardSeedNetworks/foundation/issues/397)) ([e110b9c](https://github.com/MustardSeedNetworks/foundation/commit/e110b9c9596d52a4751bb0a502720cabae4756b5)), closes [#396](https://github.com/MustardSeedNetworks/foundation/issues/396)

## [0.44.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.43.3...v0.44.0) (2026-12-14)


### Features

* **stepup:** password step-up for actions that change the host ([#395](https://github.com/MustardSeedNetworks/foundation/issues/395)) ([07f31e3](https://github.com/MustardSeedNetworks/foundation/commit/07f31e3218dabdd8ac177880ba42ab2ebac24035))

## [0.43.3](https://github.com/MustardSeedNetworks/foundation/compare/v0.43.2...v0.43.3) (2026-12-14)


### Miscellaneous

* **deps:** update node.js to v26.15.0 ([#392](https://github.com/MustardSeedNetworks/foundation/issues/392)) ([e1d579f](https://github.com/MustardSeedNetworks/foundation/commit/e1d579f7516b4d33531560fc60607543ba44e751))

## [0.43.2](https://github.com/MustardSeedNetworks/foundation/compare/v0.43.1...v0.43.2) (2026-12-11)


### Miscellaneous

* **deps:** update module golang.org/x/net to v0.64.0 [security] ([#389](https://github.com/MustardSeedNetworks/foundation/issues/389)) ([6cf1621](https://github.com/MustardSeedNetworks/foundation/commit/6cf1621f3f28ba172ee42a1549102f9931d68ea1))

## [0.43.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.43.0...v0.43.1) (2026-12-10)


### Bug Fixes

* **deps:** update module golang.org/x/sys to v0.51.0 ([#387](https://github.com/MustardSeedNetworks/foundation/issues/387)) ([afa3ba6](https://github.com/MustardSeedNetworks/foundation/commit/afa3ba68ec71a80ff4c410bd99b9b0fb6f8f9313))

## [0.43.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.42.2...v0.43.0) (2026-12-09)


### Features

* host commands, certificate download forms and in-place re-exec for UI host actions ([#385](https://github.com/MustardSeedNetworks/foundation/issues/385)) ([0d94449](https://github.com/MustardSeedNetworks/foundation/commit/0d94449acb4e7c8c684bdf0fac721b77bc80a4ff))

## [0.42.2](https://github.com/MustardSeedNetworks/foundation/compare/v0.42.1...v0.42.2) (2026-12-09)


### Bug Fixes

* **truststore:** treat missing keychain item as already removed on macOS ([#382](https://github.com/MustardSeedNetworks/foundation/issues/382)) ([4581a5a](https://github.com/MustardSeedNetworks/foundation/commit/4581a5aa01529b811eb146d77a35f74d4b01b454))

## [0.42.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.42.0...v0.42.1) (2026-12-09)


### Bug Fixes

* **deps:** move to Go 1.27.5 for stdlib CVE-2026-97047 / CVE-2026-97044 ([#378](https://github.com/MustardSeedNetworks/foundation/issues/378)) ([#379](https://github.com/MustardSeedNetworks/foundation/issues/379)) ([528d676](https://github.com/MustardSeedNetworks/foundation/commit/528d676a2537f8efb1fad65339b7d8e6ed7f241c))

## [0.42.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.41.1...v0.42.0) (2026-12-09)


### Features

* **session:** AuthenticateRequest refuses a local credential in the cookie ([#375](https://github.com/MustardSeedNetworks/foundation/issues/375)) ([1b753fe](https://github.com/MustardSeedNetworks/foundation/commit/1b753feae7548febc2bc783d22d6d3409770eb62)), closes [#374](https://github.com/MustardSeedNetworks/foundation/issues/374)

## [0.41.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.41.0...v0.41.1) (2026-12-09)


### Miscellaneous

* **deps:** update actions/setup-node action to v7.2.0 ([#373](https://github.com/MustardSeedNetworks/foundation/issues/373)) ([12f309e](https://github.com/MustardSeedNetworks/foundation/commit/12f309e5acfe965172a273ed5dd8b10cbf1d9310))

## [0.41.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.40.0...v0.41.0) (2026-12-09)


### Features

* **redact:** product credential names through redact.New ([#371](https://github.com/MustardSeedNetworks/foundation/issues/371)) ([aeee874](https://github.com/MustardSeedNetworks/foundation/commit/aeee874f4557dbcbea7074b40c38c49c3ae9f075)), closes [#370](https://github.com/MustardSeedNetworks/foundation/issues/370)

## [0.40.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.39.0...v0.40.0) (2026-12-09)


### Features

* **redact,logsetup:** shared log redactor and base slog handler ([#362](https://github.com/MustardSeedNetworks/foundation/issues/362)) ([5f5b2a6](https://github.com/MustardSeedNetworks/foundation/commit/5f5b2a69b280b9010bd96c8b47e20253c9e7128d)), closes [#361](https://github.com/MustardSeedNetworks/foundation/issues/361)

## [0.39.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.38.1...v0.39.0) (2026-12-09)


### Features

* **ratelimit:** shared per-client limiter and client address ([#366](https://github.com/MustardSeedNetworks/foundation/issues/366)) ([d5fbd63](https://github.com/MustardSeedNetworks/foundation/commit/d5fbd63670877776400f7c0abf2ec683d4d957f4))

## [0.38.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.38.0...v0.38.1) (2026-12-09)


### Bug Fixes

* **license:** read the macOS hardware UUID with gethostuuid instead of forking ioreg ([#364](https://github.com/MustardSeedNetworks/foundation/issues/364)) ([34c2da8](https://github.com/MustardSeedNetworks/foundation/commit/34c2da8fce24ca9fff7ecafef568175506e4943d)), closes [#363](https://github.com/MustardSeedNetworks/foundation/issues/363)

## [0.38.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.37.0...v0.38.0) (2026-12-09)


### Features

* **session:** pending second-factor step and local CLI credential ([#358](https://github.com/MustardSeedNetworks/foundation/issues/358)) ([d715e7e](https://github.com/MustardSeedNetworks/foundation/commit/d715e7ebe1e06c4811b8638dd36ffc0f445620f8)), closes [#357](https://github.com/MustardSeedNetworks/foundation/issues/357)

## [0.37.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.36.1...v0.37.0) (2026-12-09)


### Features

* **apierr:** WriteJSON answers an encode failure in the fleet shape ([#355](https://github.com/MustardSeedNetworks/foundation/issues/355)) ([2a6244c](https://github.com/MustardSeedNetworks/foundation/commit/2a6244c967b9a4e0d0df6621182ab561e770d8ac)), closes [#320](https://github.com/MustardSeedNetworks/foundation/issues/320)

## [0.36.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.36.0...v0.36.1) (2026-12-08)


### Bug Fixes

* **apierr:** choose a middleware refusal's hint from its code ([#354](https://github.com/MustardSeedNetworks/foundation/issues/354)) ([cf14279](https://github.com/MustardSeedNetworks/foundation/commit/cf14279f9862f93e656222f51d2116bc108914c1)), closes [#319](https://github.com/MustardSeedNetworks/foundation/issues/319)

## [0.36.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.35.3...v0.36.0) (2026-12-08)


### Features

* **buildinfo,httpserver:** shared /__version contract and certificate fingerprint ([#352](https://github.com/MustardSeedNetworks/foundation/issues/352)) ([9b86403](https://github.com/MustardSeedNetworks/foundation/commit/9b86403f98714413e7c2aa0d354b35c230867f43)), closes [#349](https://github.com/MustardSeedNetworks/foundation/issues/349) [#350](https://github.com/MustardSeedNetworks/foundation/issues/350)

## [0.35.3](https://github.com/MustardSeedNetworks/foundation/compare/v0.35.2...v0.35.3) (2026-12-08)


### Documentation

* **adr:** note that design B removed env-var seeding (ADR 0005) ([#348](https://github.com/MustardSeedNetworks/foundation/issues/348)) ([dd71f47](https://github.com/MustardSeedNetworks/foundation/commit/dd71f471179652f51e4c7fed0a5604f2c36def15))

## [0.35.2](https://github.com/MustardSeedNetworks/foundation/compare/v0.35.1...v0.35.2) (2026-12-08)


### Documentation

* add contributing guide with the pr-body pre-check ([#227](https://github.com/MustardSeedNetworks/foundation/issues/227)) ([ab4de6f](https://github.com/MustardSeedNetworks/foundation/commit/ab4de6f4a0d5de7496ec8ca69f622ed63608f141)), closes [#226](https://github.com/MustardSeedNetworks/foundation/issues/226)

## [0.35.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.35.0...v0.35.1) (2026-12-08)


### Documentation

* **adr:** say env seeding is skipped over an old credentials.json (ADR 0005) ([#268](https://github.com/MustardSeedNetworks/foundation/issues/268)) ([5d062ef](https://github.com/MustardSeedNetworks/foundation/commit/5d062ef2b3adf2f65c6d6dc4d899dd989a9985b1))

## [0.35.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.34.1...v0.35.0) (2026-12-08)


### Features

* **apierr:** per-input details and a log scrubber hook (ADR 0006 amendment) ([#343](https://github.com/MustardSeedNetworks/foundation/issues/343)) ([9f1e0c7](https://github.com/MustardSeedNetworks/foundation/commit/9f1e0c73515b9e85128a29b0680ac9ee17c01a08))

## [0.34.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.34.0...v0.34.1) (2026-12-08)


### Bug Fixes

* **deps:** update module github.com/golang-jwt/jwt/v5 to v5.4.0 ([#340](https://github.com/MustardSeedNetworks/foundation/issues/340)) ([397beff](https://github.com/MustardSeedNetworks/foundation/commit/397beff9a7da631b3653e54bc626595e0bc6f3d8))

## [0.34.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.33.0...v0.34.0) (2026-12-07)


### Features

* **logsafe:** export the log-value sanitiser authlog uses ([#338](https://github.com/MustardSeedNetworks/foundation/issues/338)) ([75dd890](https://github.com/MustardSeedNetworks/foundation/commit/75dd89091c34167cd04b72d895a7088eaa3a9f4e)), closes [#337](https://github.com/MustardSeedNetworks/foundation/issues/337)

## [0.33.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.32.1...v0.33.0) (2026-12-07)


### Features

* **truststore:** export RemoveUnrecorded for products that drive Install themselves ([#335](https://github.com/MustardSeedNetworks/foundation/issues/335)) ([31541fb](https://github.com/MustardSeedNetworks/foundation/commit/31541fb6bc74d5094521f81a5a2ff20fb3c68a5b))

## [0.32.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.32.0...v0.32.1) (2026-12-07)


### Bug Fixes

* **truststore:** remove roots an unrecorded install-ca trusted ([#332](https://github.com/MustardSeedNetworks/foundation/issues/332)) ([c590a32](https://github.com/MustardSeedNetworks/foundation/commit/c590a325c3c96efa0a3fe90dfbfcffd4fae6a204)), closes [#331](https://github.com/MustardSeedNetworks/foundation/issues/331)

## [0.32.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.31.1...v0.32.0) (2026-12-07)


### Features

* **truststore:** install-ca records exactly the bytes it trusts ([#329](https://github.com/MustardSeedNetworks/foundation/issues/329)) ([2901a27](https://github.com/MustardSeedNetworks/foundation/commit/2901a2780d51dd34a511fd80cc5e7ecf6439665b)), closes [#328](https://github.com/MustardSeedNetworks/foundation/issues/328)

## [0.31.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.31.0...v0.31.1) (2026-12-07)


### Documentation

* **adr:** a sign-in lockout answers like a wrong password (ADR 0006 amendment) ([#326](https://github.com/MustardSeedNetworks/foundation/issues/326)) ([9e845c3](https://github.com/MustardSeedNetworks/foundation/commit/9e845c313c9b83a6f02b01a726a0ff498746fde8))

## [0.31.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.30.0...v0.31.0) (2026-12-07)


### Features

* **truststore:** trust only the exact certificate the product generates for this host ([#322](https://github.com/MustardSeedNetworks/foundation/issues/322)) ([9bb2369](https://github.com/MustardSeedNetworks/foundation/commit/9bb2369e9555a3b2f46a1f390bab2de6a746a4f2)), closes [#308](https://github.com/MustardSeedNetworks/foundation/issues/308)

## [0.30.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.29.5...v0.30.0) (2026-12-07)


### Features

* **truststore:** a root-only record of the certificate install-ca trusted ([#318](https://github.com/MustardSeedNetworks/foundation/issues/318)) ([5d9856f](https://github.com/MustardSeedNetworks/foundation/commit/5d9856fd8fa7eaccfd8fd2e097e57e96b2397ca3))

## [0.29.5](https://github.com/MustardSeedNetworks/foundation/compare/v0.29.4...v0.29.5) (2026-12-07)


### Bug Fixes

* **httpserver:** judge the certificate Locator trusts, not the key beside it ([#315](https://github.com/MustardSeedNetworks/foundation/issues/315)) ([8682336](https://github.com/MustardSeedNetworks/foundation/commit/86823362e758a8df2efed78a5e4f9627b2e7bde4))

## [0.29.4](https://github.com/MustardSeedNetworks/foundation/compare/v0.29.3...v0.29.4) (2026-12-07)


### Miscellaneous

* **deps:** update node.js to v26.14.0 ([#312](https://github.com/MustardSeedNetworks/foundation/issues/312)) ([06a594a](https://github.com/MustardSeedNetworks/foundation/commit/06a594a803f3ba3f32f22f2ba856cd6a211411e3))

## [0.29.3](https://github.com/MustardSeedNetworks/foundation/compare/v0.29.2...v0.29.3) (2026-12-02)


### Miscellaneous

* **deps:** update github actions ([#310](https://github.com/MustardSeedNetworks/foundation/issues/310)) ([49c7e17](https://github.com/MustardSeedNetworks/foundation/commit/49c7e17d54141f2688400a1378c0f97624e3a6ba))

## [0.29.2](https://github.com/MustardSeedNetworks/foundation/compare/v0.29.1...v0.29.2) (2026-11-30)


### Bug Fixes

* **httpserver:** constrain the self-signed CA to its own names ([#306](https://github.com/MustardSeedNetworks/foundation/issues/306)) ([aa259f4](https://github.com/MustardSeedNetworks/foundation/commit/aa259f46a564a980007517b3ad78d766da7bde47)), closes [#305](https://github.com/MustardSeedNetworks/foundation/issues/305)

## [0.29.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.29.0...v0.29.1) (2026-11-30)


### Bug Fixes

* **apierr:** keep the middleware's status in ErrorFunc and retract v0.28.0 ([#303](https://github.com/MustardSeedNetworks/foundation/issues/303)) ([77cb0da](https://github.com/MustardSeedNetworks/foundation/commit/77cb0da97ffa935afb3115ea8e66625f5fb2158f))

## [0.29.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.28.1...v0.29.0) (2026-11-30)


### ⚠ BREAKING CHANGES

* **apierr:** license.ErrLicenseInvalid is removed; rejections carry a reason-specific message instead.

### Features

* **apierr:** one actionable error shape, cause classifier and typed licence reasons ([#299](https://github.com/MustardSeedNetworks/foundation/issues/299)) ([7dcc24d](https://github.com/MustardSeedNetworks/foundation/commit/7dcc24ddc574f104e77d94b66670eede75cff028))

## [0.28.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.28.0...v0.28.1) (2026-11-30)


### Bug Fixes

* **truststore:** never trust from cwd, install parsed bytes, exact uninstall ([#298](https://github.com/MustardSeedNetworks/foundation/issues/298)) ([b9ec656](https://github.com/MustardSeedNetworks/foundation/commit/b9ec6562518649867d1d0d320724505062a46e17)), closes [#297](https://github.com/MustardSeedNetworks/foundation/issues/297)

## [0.28.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.27.2...v0.28.0) (2026-11-30)


### Features

* **truststore:** one install-ca core and installed-cert resolution for the fleet ([#295](https://github.com/MustardSeedNetworks/foundation/issues/295)) ([9f9e2ce](https://github.com/MustardSeedNetworks/foundation/commit/9f9e2cef15c72f6432f844115afa0fceaaeb0f5a))

## [0.27.2](https://github.com/MustardSeedNetworks/foundation/compare/v0.27.1...v0.27.2) (2026-11-30)


### Miscellaneous

* release main ([#293](https://github.com/MustardSeedNetworks/foundation/issues/293)) ([440dce6](https://github.com/MustardSeedNetworks/foundation/commit/440dce6ca50d56db7a19e12ad49af83d3512eea0))

## [0.27.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.27.0...v0.27.1) (2026-11-29)


### Bug Fixes

* **deps:** update module github.com/sigstore/sigstore-go to v1.4.1 ([#286](https://github.com/MustardSeedNetworks/foundation/issues/286)) ([2ecdbbd](https://github.com/MustardSeedNetworks/foundation/commit/2ecdbbd3e7e53c868aa06ea4f50817ab4d667ff7))

## [0.27.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.26.0...v0.27.0) (2026-11-29)


### ⚠ BREAKING CHANGES

* **recovery:** Recover(ctx, token, apply) and Apply func(ctx) error; the password hash is no longer a parameter.

### Features

* **recovery:** check the token before the password is hashed ([#282](https://github.com/MustardSeedNetworks/foundation/issues/282)) ([8fd49a7](https://github.com/MustardSeedNetworks/foundation/commit/8fd49a726ef33b0cbc18de3f064dc4eb108bee44))

## [0.26.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.25.0...v0.26.0) (2026-11-29)


### Features

* **lockout:** bound setup and recovery hashing with the login caps ([#280](https://github.com/MustardSeedNetworks/foundation/issues/280)) ([1836442](https://github.com/MustardSeedNetworks/foundation/commit/1836442bfb73871e41200b3d7a75506bd9938aa8))

## [0.25.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.24.0...v0.25.0) (2026-11-29)


### Features

* **recovery:** report the outstanding recovery token ([#277](https://github.com/MustardSeedNetworks/foundation/issues/277)) ([bbeea63](https://github.com/MustardSeedNetworks/foundation/commit/bbeea635e8f551f2a113fccfb9bc24ee1cdbdce0))

## [0.24.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.23.0...v0.24.0) (2026-11-28)


### Features

* **recovery:** root-only token that resets a password and clears second factors ([#274](https://github.com/MustardSeedNetworks/foundation/issues/274)) ([f8832a4](https://github.com/MustardSeedNetworks/foundation/commit/f8832a43a57f3d45373ae99e734dc91cc1ebc30b))

## [0.23.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.22.0...v0.23.0) (2026-11-28)


### Features

* **setupcode:** one-time first-run setup code and headless password helpers ([#272](https://github.com/MustardSeedNetworks/foundation/issues/272)) ([b499986](https://github.com/MustardSeedNetworks/foundation/commit/b4999861f561cb1d95a5cee73a7ba91888a8b26e))

## [0.22.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.21.0...v0.22.0) (2026-11-28)


### Features

* **passwordpolicy:** one password policy check shared by every product ([#263](https://github.com/MustardSeedNetworks/foundation/issues/263)) ([272c27b](https://github.com/MustardSeedNetworks/foundation/commit/272c27b5fa1eb2e554c3b11163a386cbbeb8bddb))

## [0.21.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.20.0...v0.21.0) (2026-11-28)


### Features

* **authlog:** add the shared auth.forbidden emitter ([#260](https://github.com/MustardSeedNetworks/foundation/issues/260)) ([753bd3b](https://github.com/MustardSeedNetworks/foundation/commit/753bd3bde3490e4cd86937aa601b6c699bc831d2))

## [0.20.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.19.0...v0.20.0) (2026-11-28)


### Features

* **totp:** add RFC 6238 TOTP with replay protection over credstore ([#266](https://github.com/MustardSeedNetworks/foundation/issues/266)) ([5d8a87b](https://github.com/MustardSeedNetworks/foundation/commit/5d8a87b1fca8a3fc3facb6ad5f98c9105f09bf5c))

## [0.19.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.18.0...v0.19.0) (2026-11-28)


### Features

* **session:** add the shared session with rotating refresh tokens ([#264](https://github.com/MustardSeedNetworks/foundation/issues/264)) ([60a0588](https://github.com/MustardSeedNetworks/foundation/commit/60a0588453ad36e3a80f81065ad06905cdf1cdba))

## [0.18.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.17.0...v0.18.0) (2026-11-28)


### Features

* **lockout:** add the shared login lockout and verify gate ([#262](https://github.com/MustardSeedNetworks/foundation/issues/262)) ([7b4998d](https://github.com/MustardSeedNetworks/foundation/commit/7b4998d5cd12dc19acba5555686c4565680e6b00))

## [0.17.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.16.3...v0.17.0) (2026-11-28)


### Features

* **credstore:** add the encrypted credential store (ADR 0005) ([#256](https://github.com/MustardSeedNetworks/foundation/issues/256)) ([95a2b79](https://github.com/MustardSeedNetworks/foundation/commit/95a2b790be8594186030c96f8ee9172fb01affbd))

## [0.16.3](https://github.com/MustardSeedNetworks/foundation/compare/v0.16.2...v0.16.3) (2026-11-28)


### Documentation

* **adr:** record the encrypted credential store decision (ADR 0005) ([#250](https://github.com/MustardSeedNetworks/foundation/issues/250)) ([dc3b6e0](https://github.com/MustardSeedNetworks/foundation/commit/dc3b6e0d45a35beab468292386b598117bb906f5))

## [0.16.2](https://github.com/MustardSeedNetworks/foundation/compare/v0.16.1...v0.16.2) (2026-11-28)


### Miscellaneous

* **deps:** update amannn/action-semantic-pull-request action to v6.1.3 ([#247](https://github.com/MustardSeedNetworks/foundation/issues/247)) ([d63c427](https://github.com/MustardSeedNetworks/foundation/commit/d63c427d5fe8626eae37b3a4e420afa566d4fc60))

## [0.16.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.16.0...v0.16.1) (2026-11-27)


### Bug Fixes

* **securedir:** own Windows directories as Administrators when elevated ([#244](https://github.com/MustardSeedNetworks/foundation/issues/244)) ([652485b](https://github.com/MustardSeedNetworks/foundation/commit/652485bc168d3dc6ad4474ad9840798237c822d8)), closes [#243](https://github.com/MustardSeedNetworks/foundation/issues/243)

## [0.16.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.15.6...v0.16.0) (2026-11-27)


### Features

* **password:** add a test-only work factor ([#242](https://github.com/MustardSeedNetworks/foundation/issues/242)) ([4b589d0](https://github.com/MustardSeedNetworks/foundation/commit/4b589d016513b17fe704237ce97ba60bd371cf9f)), closes [#241](https://github.com/MustardSeedNetworks/foundation/issues/241)

## [0.15.6](https://github.com/MustardSeedNetworks/foundation/compare/v0.15.5...v0.15.6) (2026-11-27)


### Bug Fixes

* **httpserver:** resolve an empty or relative CertDir against the working directory ([#239](https://github.com/MustardSeedNetworks/foundation/issues/239)) ([14c6f1f](https://github.com/MustardSeedNetworks/foundation/commit/14c6f1f06e79f5d1f14efa80c0f37ae5225b2ae7)), closes [#225](https://github.com/MustardSeedNetworks/foundation/issues/225)

## [0.15.5](https://github.com/MustardSeedNetworks/foundation/compare/v0.15.4...v0.15.5) (2026-11-27)


### Miscellaneous

* **deps:** update github/codeql-action action to v4.39.4 ([#237](https://github.com/MustardSeedNetworks/foundation/issues/237)) ([1533ff9](https://github.com/MustardSeedNetworks/foundation/commit/1533ff9d86839fd810f0cea8d5ff2ee60b4e9d31))

## [0.15.4](https://github.com/MustardSeedNetworks/foundation/compare/v0.15.3...v0.15.4) (2026-11-26)


### Miscellaneous

* **deps:** update ossf/scorecard-action action to v2.6.0 ([#235](https://github.com/MustardSeedNetworks/foundation/issues/235)) ([13c4f56](https://github.com/MustardSeedNetworks/foundation/commit/13c4f5684d3958333ab99fb19ee2cf954ad6ee65))

## [0.15.3](https://github.com/MustardSeedNetworks/foundation/compare/v0.15.2...v0.15.3) (2026-11-26)


### Miscellaneous

* **deps:** update actions/create-github-app-token action to v3.4.0 ([#233](https://github.com/MustardSeedNetworks/foundation/issues/233)) ([b0ac14c](https://github.com/MustardSeedNetworks/foundation/commit/b0ac14cd4de29fbc9470de8a616a1b297d34b34a))

## [0.15.2](https://github.com/MustardSeedNetworks/foundation/compare/v0.15.1...v0.15.2) (2026-11-25)


### Miscellaneous

* release main ([#231](https://github.com/MustardSeedNetworks/foundation/issues/231)) ([87eb8af](https://github.com/MustardSeedNetworks/foundation/commit/87eb8afbf3b63806a08ccecf5b069621faac8bc5))

## [0.15.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.15.0...v0.15.1) (2026-11-24)


### Miscellaneous

* **deps:** update actions/setup-go action to v7.1.0 ([#228](https://github.com/MustardSeedNetworks/foundation/issues/228)) ([6ce53aa](https://github.com/MustardSeedNetworks/foundation/commit/6ce53aab59c1cab992c6101f47301870c6fead3f))

## [0.15.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.14.14...v0.15.0) (2026-11-22)


### Features

* **securedir:** add fail-closed private directory and file helpers ([#223](https://github.com/MustardSeedNetworks/foundation/issues/223)) ([f2f45c3](https://github.com/MustardSeedNetworks/foundation/commit/f2f45c3eb37e3353d5867cbb077850e5450215d8))

## [0.14.14](https://github.com/MustardSeedNetworks/foundation/compare/v0.14.13...v0.14.14) (2026-11-20)


### Bug Fixes

* **deps:** update module golang.org/x/sys to v0.50.0 ([#211](https://github.com/MustardSeedNetworks/foundation/issues/211)) ([53efbb2](https://github.com/MustardSeedNetworks/foundation/commit/53efbb2e4485730862820223f9045f6b2538cc98))

## [0.14.13](https://github.com/MustardSeedNetworks/foundation/compare/v0.14.12...v0.14.13) (2026-11-20)


### Miscellaneous

* **deps:** update github/codeql-action action to v4.39.3 ([#206](https://github.com/MustardSeedNetworks/foundation/issues/206)) ([6c5ccf1](https://github.com/MustardSeedNetworks/foundation/commit/6c5ccf14658c1fefb3e8289af515ca0365bb8dfb))

## [0.14.12](https://github.com/MustardSeedNetworks/foundation/compare/v0.14.11...v0.14.12) (2026-11-20)


### Bug Fixes

* **deps:** update module golang.org/x/crypto to v0.59.0 [security] ([#217](https://github.com/MustardSeedNetworks/foundation/issues/217)) ([4a684a9](https://github.com/MustardSeedNetworks/foundation/commit/4a684a94637bb91ef3800425bef379330bedcda0))

## [0.14.11](https://github.com/MustardSeedNetworks/foundation/compare/v0.14.10...v0.14.11) (2026-11-20)


### Bug Fixes

* **deps:** move to Go 1.27.4 for GO-2026-6859 ([#215](https://github.com/MustardSeedNetworks/foundation/issues/215)) ([fc344c5](https://github.com/MustardSeedNetworks/foundation/commit/fc344c502edd33e0fe4f8a7c3292c26eea5b7ee8))

## [0.14.10](https://github.com/MustardSeedNetworks/foundation/compare/v0.14.9...v0.14.10) (2026-11-17)


### Miscellaneous

* **deps:** update node.js to v26.13.1 ([#212](https://github.com/MustardSeedNetworks/foundation/issues/212)) ([d3a5193](https://github.com/MustardSeedNetworks/foundation/commit/d3a5193936ce30b77c8680c03aee41944be0f99b))

## [0.14.9](https://github.com/MustardSeedNetworks/foundation/compare/v0.14.8...v0.14.9) (2026-11-12)


### Miscellaneous

* release main ([#209](https://github.com/MustardSeedNetworks/foundation/issues/209)) ([1c0a826](https://github.com/MustardSeedNetworks/foundation/commit/1c0a826fe3b10909978e1f3d76f8360dcaec6929))

## [0.14.8](https://github.com/MustardSeedNetworks/foundation/compare/v0.14.7...v0.14.8) (2026-11-10)


### Miscellaneous

* **deps:** update github/codeql-action action to v4.39.2 ([#204](https://github.com/MustardSeedNetworks/foundation/issues/204)) ([6ee3d0e](https://github.com/MustardSeedNetworks/foundation/commit/6ee3d0e6b0d5420d3f3560769273e7259a0f50d9))

## [0.14.7](https://github.com/MustardSeedNetworks/foundation/compare/v0.14.6...v0.14.7) (2026-11-07)


### Bug Fixes

* **deps:** update module go.yaml.in/yaml/v3 to v3.0.6 ([#202](https://github.com/MustardSeedNetworks/foundation/issues/202)) ([432b0fe](https://github.com/MustardSeedNetworks/foundation/commit/432b0fe4f8a83cbe0ff4bb080c0c86fb3aa7266a))

## [0.14.6](https://github.com/MustardSeedNetworks/foundation/compare/v0.14.5...v0.14.6) (2026-11-06)


### Bug Fixes

* **deps:** update module github.com/sigstore/sigstore-go to v1.4.0 ([#200](https://github.com/MustardSeedNetworks/foundation/issues/200)) ([8385af5](https://github.com/MustardSeedNetworks/foundation/commit/8385af5a9563761c81398383531c9ac6fd629f2c))

## [0.14.5](https://github.com/MustardSeedNetworks/foundation/compare/v0.14.4...v0.14.5) (2026-11-04)


### Miscellaneous

* **deps:** update node.js to v26.13.0 ([#198](https://github.com/MustardSeedNetworks/foundation/issues/198)) ([4fac4ce](https://github.com/MustardSeedNetworks/foundation/commit/4fac4ce7f872adfa9fac43a7dc27d81395bf0292))

## [0.14.4](https://github.com/MustardSeedNetworks/foundation/compare/v0.14.3...v0.14.4) (2026-10-30)


### Miscellaneous

* release main ([#195](https://github.com/MustardSeedNetworks/foundation/issues/195)) ([a305099](https://github.com/MustardSeedNetworks/foundation/commit/a3050997aa86f3f78dc361d23eddf1a91485b6b2))

## [0.14.3](https://github.com/MustardSeedNetworks/foundation/compare/v0.14.2...v0.14.3) (2026-10-28)


### Miscellaneous

* **deps:** update github/codeql-action action to v4.39.1 ([#191](https://github.com/MustardSeedNetworks/foundation/issues/191)) ([207f256](https://github.com/MustardSeedNetworks/foundation/commit/207f2562c9641ea64e0677d3fa56343934234d43))

## [0.14.2](https://github.com/MustardSeedNetworks/foundation/compare/v0.14.1...v0.14.2) (2026-10-28)


### Miscellaneous

* release main ([#189](https://github.com/MustardSeedNetworks/foundation/issues/189)) ([2cb2be9](https://github.com/MustardSeedNetworks/foundation/commit/2cb2be98f117927bd9d119aa6ebb51cf60f804f3))

## [0.14.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.14.0...v0.14.1) (2026-10-28)


### Miscellaneous

* **deps:** update node.js to v26.12.1 ([#187](https://github.com/MustardSeedNetworks/foundation/issues/187)) ([adb6183](https://github.com/MustardSeedNetworks/foundation/commit/adb6183900d9b1178c36abc087bc5236261c1ef1))

## [0.14.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.13.17...v0.14.0) (2026-10-27)


### Features

* **auth-ui:** ship as a GitHub release asset instead of npm ([#150](https://github.com/MustardSeedNetworks/foundation/issues/150)) ([48afad6](https://github.com/MustardSeedNetworks/foundation/commit/48afad6633af264b12830b409fa24416f69287fc))

## [0.13.17](https://github.com/MustardSeedNetworks/foundation/compare/v0.13.16...v0.13.17) (2026-10-27)


### Bug Fixes

* **supervise:** set every worker's cancel before launching any ([#165](https://github.com/MustardSeedNetworks/foundation/issues/165)) ([d820e0a](https://github.com/MustardSeedNetworks/foundation/commit/d820e0a980253d1f0a9c5bbe9d51688ae20219ea)), closes [#164](https://github.com/MustardSeedNetworks/foundation/issues/164)

## [0.13.16](https://github.com/MustardSeedNetworks/foundation/compare/v0.13.15...v0.13.16) (2026-10-23)


### Miscellaneous

* **deps:** update dependency golangci/golangci-lint to v2.15.0 ([#183](https://github.com/MustardSeedNetworks/foundation/issues/183)) ([7685dc9](https://github.com/MustardSeedNetworks/foundation/commit/7685dc9813acdc99200dccc6f33ff49453ba1f6a))

## [0.13.15](https://github.com/MustardSeedNetworks/foundation/compare/v0.13.14...v0.13.15) (2026-10-23)


### Miscellaneous

* **deps:** update mustardseednetworks/.github action to v1.14.0 ([#176](https://github.com/MustardSeedNetworks/foundation/issues/176)) ([490e3ac](https://github.com/MustardSeedNetworks/foundation/commit/490e3ac8cd1f2d340311476e2cbf8004b3cc8c5f))

## [0.13.14](https://github.com/MustardSeedNetworks/foundation/compare/v0.13.13...v0.13.14) (2026-10-23)


### Miscellaneous

* **deps:** update github/codeql-action action to v4.39.0 ([#175](https://github.com/MustardSeedNetworks/foundation/issues/175)) ([90eecfc](https://github.com/MustardSeedNetworks/foundation/commit/90eecfcf82f4c0ad00c53247b39fd6b4ebbae8c0))

## [0.13.13](https://github.com/MustardSeedNetworks/foundation/compare/v0.13.12...v0.13.13) (2026-10-23)


### Miscellaneous

* release main ([#179](https://github.com/MustardSeedNetworks/foundation/issues/179)) ([c661755](https://github.com/MustardSeedNetworks/foundation/commit/c6617558b744c0db43d95939292289dc8dd8947e))

## [0.13.12](https://github.com/MustardSeedNetworks/foundation/compare/v0.13.11...v0.13.12) (2026-10-23)


### Miscellaneous

* release main ([#177](https://github.com/MustardSeedNetworks/foundation/issues/177)) ([1fc961a](https://github.com/MustardSeedNetworks/foundation/commit/1fc961adeb2be11f06577a14f56d817fdd42dc4d))

## [0.13.11](https://github.com/MustardSeedNetworks/foundation/compare/v0.13.10...v0.13.11) (2026-10-21)


### Continuous Integration

* **conformance:** gate CI Complete on the fleet conformance check ([#167](https://github.com/MustardSeedNetworks/foundation/issues/167)) ([45d265e](https://github.com/MustardSeedNetworks/foundation/commit/45d265eba4371b03067a8fc9cee0e287c8e20d61))

## [0.13.10](https://github.com/MustardSeedNetworks/foundation/compare/v0.13.9...v0.13.10) (2026-10-21)


### Bug Fixes

* **deps:** build with Go 1.27.3 for GO-2026-6809 ([#169](https://github.com/MustardSeedNetworks/foundation/issues/169)) ([87ba5f3](https://github.com/MustardSeedNetworks/foundation/commit/87ba5f32bc1c38b6e418671e6b53ad00c79133cf)), closes [#168](https://github.com/MustardSeedNetworks/foundation/issues/168)

## [0.13.9](https://github.com/MustardSeedNetworks/foundation/compare/v0.13.8...v0.13.9) (2026-10-21)


### Miscellaneous

* **deps:** update node.js to v26.12.0 ([#162](https://github.com/MustardSeedNetworks/foundation/issues/162)) ([8d1bd38](https://github.com/MustardSeedNetworks/foundation/commit/8d1bd3894a5c1d2232690641bd4ee777c42812ab))

## [0.13.8](https://github.com/MustardSeedNetworks/foundation/compare/v0.13.7...v0.13.8) (2026-10-20)


### Miscellaneous

* **deps:** update actions/create-github-app-token action to v3.3.0 ([#158](https://github.com/MustardSeedNetworks/foundation/issues/158)) ([5e377fa](https://github.com/MustardSeedNetworks/foundation/commit/5e377faff81c3b47f874f908977774f196376045))

## [0.13.7](https://github.com/MustardSeedNetworks/foundation/compare/v0.13.6...v0.13.7) (2026-10-20)


### Miscellaneous

* release main ([#159](https://github.com/MustardSeedNetworks/foundation/issues/159)) ([e2458c5](https://github.com/MustardSeedNetworks/foundation/commit/e2458c5e075dcf8cfa176c175621a522c85e256e))

## [0.13.6](https://github.com/MustardSeedNetworks/foundation/compare/v0.13.5...v0.13.6) (2026-10-19)


### Miscellaneous

* **deps:** update ossf/scorecard-action action to v2.5.0 ([#155](https://github.com/MustardSeedNetworks/foundation/issues/155)) ([3d720f9](https://github.com/MustardSeedNetworks/foundation/commit/3d720f9894bd9e99dbf806fea80407783cad722e))

## [0.13.5](https://github.com/MustardSeedNetworks/foundation/compare/v0.13.4...v0.13.5) (2026-10-17)


### Continuous Integration

* stop re-running the full suite on push to main ([#153](https://github.com/MustardSeedNetworks/foundation/issues/153)) ([1b5f7a0](https://github.com/MustardSeedNetworks/foundation/commit/1b5f7a0600ebb99d99c658ce249935937795e998))

## [0.13.4](https://github.com/MustardSeedNetworks/foundation/compare/v0.13.3...v0.13.4) (2026-10-17)


### Bug Fixes

* **deps:** update module golang.org/x/crypto to v0.58.0 ([#132](https://github.com/MustardSeedNetworks/foundation/issues/132)) ([0fffaef](https://github.com/MustardSeedNetworks/foundation/commit/0fffaefb53cf9f49232316be6f90cb04900aaa40))

## [0.13.3](https://github.com/MustardSeedNetworks/foundation/compare/v0.13.2...v0.13.3) (2026-10-17)


### Continuous Integration

* pin semgrep workflow that skips merge-group uploads ([#148](https://github.com/MustardSeedNetworks/foundation/issues/148)) ([18cb698](https://github.com/MustardSeedNetworks/foundation/commit/18cb69836a1e1101592490d3440ac4aff8b5b046))

## [0.13.2](https://github.com/MustardSeedNetworks/foundation/compare/v0.13.1...v0.13.2) (2026-10-17)


### Continuous Integration

* rebase renovate when behind and guard sarif uploads ([#146](https://github.com/MustardSeedNetworks/foundation/issues/146)) ([9a5d108](https://github.com/MustardSeedNetworks/foundation/commit/9a5d108450e045b20d2bb3f145acfc4165cd81c8))

## [0.13.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.13.0...v0.13.1) (2026-10-17)


### Bug Fixes

* **release:** start auth-ui at 0.1.0 and undo the 1.x releases ([#143](https://github.com/MustardSeedNetworks/foundation/issues/143)) ([fae26a4](https://github.com/MustardSeedNetworks/foundation/commit/fae26a473043385d0924485af68bf14d408c1f80))

## [0.13.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.12.0...v0.13.0) (2026-10-17)


### ⚠ BREAKING CHANGES

* **license:** the Linux fingerprint changes, so licences bound to a Linux host must be re-issued, and a host or container without /etc/machine-id cannot activate (owner decision on #108, pre-1.0, no compat path).
* **license:** the darwin fingerprint changes, so licences bound to a Mac must be re-issued (owner decision on #108, pre-1.0, no compat path).
* **httpserver:** EnsureCertificate takes a *slog.Logger as its first argument.

### Features

* **corebluetooth:** bind CoreBluetooth for LE scanning on macOS ([#138](https://github.com/MustardSeedNetworks/foundation/issues/138)) ([40263cd](https://github.com/MustardSeedNetworks/foundation/commit/40263cdc6b70ea56ecd9651cef246b84b25cc2c3)), closes [#137](https://github.com/MustardSeedNetworks/foundation/issues/137)
* **corewlan:** add CoreWLAN binding for macOS Wi-Fi scanning ([#5](https://github.com/MustardSeedNetworks/foundation/issues/5)) ([55f994d](https://github.com/MustardSeedNetworks/foundation/commit/55f994d5729489eb32176384cd059d45b246f843))
* **corewlan:** add interface control, saved networks and power ([#6](https://github.com/MustardSeedNetworks/foundation/issues/6)) ([d029965](https://github.com/MustardSeedNetworks/foundation/commit/d0299653ba34bb1cc9e5a52ae24a5a43c53308e2))
* **corewlan:** expose Location Services authorization state ([#8](https://github.com/MustardSeedNetworks/foundation/issues/8)) ([9c3eac9](https://github.com/MustardSeedNetworks/foundation/commit/9c3eac9e84455036c68cb164611010ba3cee309e))
* **csrf:** add Manager.Revoke for logout token revocation ([#1](https://github.com/MustardSeedNetworks/foundation/issues/1)) ([173650c](https://github.com/MustardSeedNetworks/foundation/commit/173650c5da49701ef2abe4eb1c2ee58db9724a4a))
* **csrf:** let a product derive the CSRF session key ([#72](https://github.com/MustardSeedNetworks/foundation/issues/72)) ([5b93580](https://github.com/MustardSeedNetworks/foundation/commit/5b935801bd84a84970e005857c008c146c4c46fb)), closes [#71](https://github.com/MustardSeedNetworks/foundation/issues/71)
* **httpserver:** one TLS listener, port fallback and same-port plaintext redirect ([#52](https://github.com/MustardSeedNetworks/foundation/issues/52)) ([f15d5dd](https://github.com/MustardSeedNetworks/foundation/commit/f15d5dd7cb9a7cd00d01e5995f72e795a896ccad))
* **instance:** single-instance lock keyed on the data directory ([#48](https://github.com/MustardSeedNetworks/foundation/issues/48)) ([0886b50](https://github.com/MustardSeedNetworks/foundation/commit/0886b50e764fa9cfd1415f5f9c2e55bc05a906da)), closes [#46](https://github.com/MustardSeedNetworks/foundation/issues/46)
* **passkey:** bind single-use browser ceremonies ([#56](https://github.com/MustardSeedNetworks/foundation/issues/56)) ([3093c8a](https://github.com/MustardSeedNetworks/foundation/commit/3093c8aa854430d67964877e92a4b0a3da90cd9e))
* **passkey:** enforce shared human sign-in policy ([#54](https://github.com/MustardSeedNetworks/foundation/issues/54)) ([d80f00d](https://github.com/MustardSeedNetworks/foundation/commit/d80f00d6e7652f12d3a5f988ec8a1d2c1fa5ab3b))
* **passkey:** preserve complete credential records ([#62](https://github.com/MustardSeedNetworks/foundation/issues/62)) ([7e27aa3](https://github.com/MustardSeedNetworks/foundation/commit/7e27aa3773df72fa63cad9b021c5c32504d22dbc))
* **password:** share bounded offline hashing ([#57](https://github.com/MustardSeedNetworks/foundation/issues/57)) ([c336f59](https://github.com/MustardSeedNetworks/foundation/commit/c336f59aeb2d4c79c7da309d2f6b1b038e987b91))
* prepare independent auth UI releases ([#91](https://github.com/MustardSeedNetworks/foundation/issues/91)) ([3cd7291](https://github.com/MustardSeedNetworks/foundation/commit/3cd72919eb520090cdf981df8b7595ad473b0743))
* **release:** verify release artifacts for in-place updates ([#135](https://github.com/MustardSeedNetworks/foundation/issues/135)) ([6f00869](https://github.com/MustardSeedNetworks/foundation/commit/6f00869ad809685de0474bf3ab4e0a55daa145c9))
* **route:** shared route registrar, canonical order and OpenAPI emitter ([#60](https://github.com/MustardSeedNetworks/foundation/issues/60)) ([c50afad](https://github.com/MustardSeedNetworks/foundation/commit/c50afadb03faea9b37a2cb3bd765b7f394e42361))
* shared license (Ed25519) + CSRF module for the MSN fleet ([b41e293](https://github.com/MustardSeedNetworks/foundation/commit/b41e2936282f04184c5bc1c70d0240fde529ad05))
* **supervise:** named workers with panic recovery and ordered stop ([#50](https://github.com/MustardSeedNetworks/foundation/issues/50)) ([9ff504c](https://github.com/MustardSeedNetworks/foundation/commit/9ff504cc2c664d9fd2c7c9c844a8f4f5e89a0e5e)), closes [#47](https://github.com/MustardSeedNetworks/foundation/issues/47)
* **ui:** bootstrap shared authentication package ([#88](https://github.com/MustardSeedNetworks/foundation/issues/88)) ([e21098e](https://github.com/MustardSeedNetworks/foundation/commit/e21098ec5b82149c1bb479b2987f6c44b2f1d961))


### Bug Fixes

* **corewlan:** detect redaction from the data, not the status ([#13](https://github.com/MustardSeedNetworks/foundation/issues/13)) ([5cb024b](https://github.com/MustardSeedNetworks/foundation/commit/5cb024bc9080476e66a8935573436f6554928e89))
* **deps:** build with Go 1.27.2 and source-map-js 1.2.2 ([#112](https://github.com/MustardSeedNetworks/foundation/issues/112)) ([b6f2786](https://github.com/MustardSeedNetworks/foundation/commit/b6f27867addddb9cd1eab8b0be0f414d6a5244da)), closes [#111](https://github.com/MustardSeedNetworks/foundation/issues/111)
* **deps:** update module golang.org/x/sys to v0.49.0 ([#109](https://github.com/MustardSeedNetworks/foundation/issues/109)) ([e1e3e99](https://github.com/MustardSeedNetworks/foundation/commit/e1e3e994a6932e71dddde70a999347f5c016daf3))
* **httpserver:** advertise h2 and http/1.1 over ALPN in Listen ([#74](https://github.com/MustardSeedNetworks/foundation/issues/74)) ([38f12fc](https://github.com/MustardSeedNetworks/foundation/commit/38f12fc30a36317449e25c495bad50f94ef4ca56)), closes [#69](https://github.com/MustardSeedNetworks/foundation/issues/69)
* **httpserver:** log every self-signed certificate EnsureCertificate writes ([#77](https://github.com/MustardSeedNetworks/foundation/issues/77)) ([532a255](https://github.com/MustardSeedNetworks/foundation/commit/532a25529448f0541fa0be102922fd788b619a91)), closes [#76](https://github.com/MustardSeedNetworks/foundation/issues/76)
* **license:** adopt a new activation state only once it is saved ([#100](https://github.com/MustardSeedNetworks/foundation/issues/100)) ([52bbd60](https://github.com/MustardSeedNetworks/foundation/commit/52bbd60c9aa5d91747275d63951d337d5023041f)), closes [#41](https://github.com/MustardSeedNetworks/foundation/issues/41)
* **license:** bind persisted activation state to its signature ([#42](https://github.com/MustardSeedNetworks/foundation/issues/42)) ([c6c8c3b](https://github.com/MustardSeedNetworks/foundation/commit/c6c8c3b401e2aec65780e87e367fb72a74ef1c67)), closes [#34](https://github.com/MustardSeedNetworks/foundation/issues/34)
* **license:** classify how activation state loaded and fail closed ([#39](https://github.com/MustardSeedNetworks/foundation/issues/39)) ([859038b](https://github.com/MustardSeedNetworks/foundation/commit/859038b392ae88f7de802624f0c9e987900f4ed9)), closes [#33](https://github.com/MustardSeedNetworks/foundation/issues/33)
* **license:** identify a Linux host by its machine ID and fail without one ([#121](https://github.com/MustardSeedNetworks/foundation/issues/121)) ([07a8f75](https://github.com/MustardSeedNetworks/foundation/commit/07a8f757bb9f4ae054de49a0745e33f2ba50c62b)), closes [#108](https://github.com/MustardSeedNetworks/foundation/issues/108)
* **license:** identify a Mac by IOPlatformUUID and fail on a failed probe ([#110](https://github.com/MustardSeedNetworks/foundation/issues/110)) ([e881c3a](https://github.com/MustardSeedNetworks/foundation/commit/e881c3a7ab8411d9b1895427565c728402a7ef06))
* **license:** persist the token's own expiry on activation ([#37](https://github.com/MustardSeedNetworks/foundation/issues/37)) ([ea07e8a](https://github.com/MustardSeedNetworks/foundation/commit/ea07e8a06d8b96b6d5927f6fcad5b7db9fba376f)), closes [#32](https://github.com/MustardSeedNetworks/foundation/issues/32)
* **license:** stabilize process fingerprint ([#3](https://github.com/MustardSeedNetworks/foundation/issues/3)) ([41a0fc8](https://github.com/MustardSeedNetworks/foundation/commit/41a0fc8297152a6465c07d7bdb0e16858eb729e4))
* **route:** stop check-route-policy.sh flagging slog.Handler.Handle ([#79](https://github.com/MustardSeedNetworks/foundation/issues/79)) ([94642ae](https://github.com/MustardSeedNetworks/foundation/commit/94642ae828a21a14e563edb00fd776867ef89220)), closes [#70](https://github.com/MustardSeedNetworks/foundation/issues/70)


### Documentation

* **adr:** record the decision to hold the fleet's licence and CSRF core here ([#30](https://github.com/MustardSeedNetworks/foundation/issues/30)) ([09969c1](https://github.com/MustardSeedNetworks/foundation/commit/09969c15a8f0384c4a10aeb7d11e6ff1da72a3e4))
* **corewlan:** correct why a background agent is not prompted ([#12](https://github.com/MustardSeedNetworks/foundation/issues/12)) ([6e62191](https://github.com/MustardSeedNetworks/foundation/commit/6e62191c632162aaa2326b19ef1cd9d442d6c6b5))
* document pkg/corewlan in the package table ([#10](https://github.com/MustardSeedNetworks/foundation/issues/10)) ([bf9a2f6](https://github.com/MustardSeedNetworks/foundation/commit/bf9a2f6bd2dd9a78ceee34b1fa1449e0fdaf843d))
* **license:** name foundation as the Licensed Work ([#95](https://github.com/MustardSeedNetworks/foundation/issues/95)) ([161ff8f](https://github.com/MustardSeedNetworks/foundation/commit/161ff8f987d9380ce744ace12a53d3a2b08753ae))
* README and ADR-0001 stop saying NIAC imports pkg/license ([#67](https://github.com/MustardSeedNetworks/foundation/issues/67)) ([c18ddb1](https://github.com/MustardSeedNetworks/foundation/commit/c18ddb1b75a67bf21c84e95451843d3e1906b52d)), closes [#35](https://github.com/MustardSeedNetworks/foundation/issues/35)


### Continuous Integration

* add CodeQL analysis and gate on its open alerts ([#21](https://github.com/MustardSeedNetworks/foundation/issues/21)) ([145a1c5](https://github.com/MustardSeedNetworks/foundation/commit/145a1c585dc1736c188a5e0064ce8bf5ceafa090)), closes [#20](https://github.com/MustardSeedNetworks/foundation/issues/20)
* add the governance files fleet conformance requires (F-2 slice 2b) ([#125](https://github.com/MustardSeedNetworks/foundation/issues/125)) ([b7a829b](https://github.com/MustardSeedNetworks/foundation/commit/b7a829bd0f4a319be9058f8b72a97497fd33fdb2))
* arm auto-merge on the release PR ([#24](https://github.com/MustardSeedNetworks/foundation/issues/24)) ([6fbcb1b](https://github.com/MustardSeedNetworks/foundation/commit/6fbcb1bc96d03cc003bd05c479d69163658f47eb)), closes [#23](https://github.com/MustardSeedNetworks/foundation/issues/23)
* automate releases with release-please ([#19](https://github.com/MustardSeedNetworks/foundation/issues/19)) ([24e88d4](https://github.com/MustardSeedNetworks/foundation/commit/24e88d45c2ad9fd24bbd103db96ac9cd0836b2d6)), closes [#18](https://github.com/MustardSeedNetworks/foundation/issues/18)
* build the darwin cgo path on a macOS runner ([#7](https://github.com/MustardSeedNetworks/foundation/issues/7)) ([e8a720e](https://github.com/MustardSeedNetworks/foundation/commit/e8a720e033589713a1865098ba2edf0a7b12e15f))
* gate foundation on the fleet license check ([#65](https://github.com/MustardSeedNetworks/foundation/issues/65)) ([d9ba874](https://github.com/MustardSeedNetworks/foundation/commit/d9ba87434d87cf7fcad828d2de411266fff7c131))
* gate merges on a CI Complete aggregate ([#9](https://github.com/MustardSeedNetworks/foundation/issues/9)) ([bbe3fbe](https://github.com/MustardSeedNetworks/foundation/commit/bbe3fbe1fcdb15616ff6a6499932f2cb5067598b))
* gate unchanged paths and set job timeouts ([#127](https://github.com/MustardSeedNetworks/foundation/issues/127)) ([0cff0c8](https://github.com/MustardSeedNetworks/foundation/commit/0cff0c83dedec8b4b69be16aa0f155cdc92b9cd6))
* give main pushes their own concurrency group ([#17](https://github.com/MustardSeedNetworks/foundation/issues/17)) ([b2bf510](https://github.com/MustardSeedNetworks/foundation/commit/b2bf510deb3ba2e2630844a01ee3799f0a5da460)), closes [#16](https://github.com/MustardSeedNetworks/foundation/issues/16)
* give release-please's gh calls a repository ([#27](https://github.com/MustardSeedNetworks/foundation/issues/27)) ([844d077](https://github.com/MustardSeedNetworks/foundation/commit/844d07732e7bd66e874bb4eb3c5b6ddbc7f61e99)), closes [#26](https://github.com/MustardSeedNetworks/foundation/issues/26)
* give the shared security core the gates its consumers already have ([#15](https://github.com/MustardSeedNetworks/foundation/issues/15)) ([4dcf1a9](https://github.com/MustardSeedNetworks/foundation/commit/4dcf1a9a538e5c25819b63d14c5d8f202c661217)), closes [#14](https://github.com/MustardSeedNetworks/foundation/issues/14)
* lint PR titles as conventional commits ([#11](https://github.com/MustardSeedNetworks/foundation/issues/11)) ([63bff51](https://github.com/MustardSeedNetworks/foundation/commit/63bff513344b4fb0c4da5a61d310c33b2464479e))
* pin the license gate to the release that excludes the project itself ([#98](https://github.com/MustardSeedNetworks/foundation/issues/98)) ([5e286ec](https://github.com/MustardSeedNetworks/foundation/commit/5e286ecdc9b69cdadea0cfc353eb9c9640824f94))
* wire the fleet process workflows foundation lacks (F-2 slice 1) ([#124](https://github.com/MustardSeedNetworks/foundation/issues/124)) ([93655a3](https://github.com/MustardSeedNetworks/foundation/commit/93655a3a657faf2e74853f11d5b574d9e7c17ef6))


### Miscellaneous

* bump toolchain to Go 1.27.1, golangci-lint 2.14.0, zizmor 1.30.1 ([#82](https://github.com/MustardSeedNetworks/foundation/issues/82)) ([475c851](https://github.com/MustardSeedNetworks/foundation/commit/475c8514d46648e0e8f9e8410b81ebd8785302d6))
* **deps:** move to Go 1.27.0 ([#4](https://github.com/MustardSeedNetworks/foundation/issues/4)) ([2808454](https://github.com/MustardSeedNetworks/foundation/commit/28084543a9a9436907fabd44ca4f0928dba6063f))
* **deps:** update actions/checkout action to v7.0.1 ([#140](https://github.com/MustardSeedNetworks/foundation/issues/140)) ([cd9392d](https://github.com/MustardSeedNetworks/foundation/commit/cd9392d4df5b6782abf83aa5670dc928c9824e5f))
* **deps:** update github actions ([#103](https://github.com/MustardSeedNetworks/foundation/issues/103)) ([6d235b7](https://github.com/MustardSeedNetworks/foundation/commit/6d235b731d66a4262fb178d6e02ac9599e0ff390))
* **deps:** update npm to v12.2.0 ([#104](https://github.com/MustardSeedNetworks/foundation/issues/104)) ([8e34263](https://github.com/MustardSeedNetworks/foundation/commit/8e3426392422bf7e69afaa174e01d7ab01ee16d9))
* **main:** release 0.10.0 ([#136](https://github.com/MustardSeedNetworks/foundation/issues/136)) ([d175f5b](https://github.com/MustardSeedNetworks/foundation/commit/d175f5b3fdcc3e5960183b68768b41413e3848b9))
* **main:** release 0.11.0 ([#139](https://github.com/MustardSeedNetworks/foundation/issues/139)) ([00bd376](https://github.com/MustardSeedNetworks/foundation/commit/00bd3769f1d4efd137ddab8d058ef9c0116acd27))
* **main:** release 0.5.10 ([#49](https://github.com/MustardSeedNetworks/foundation/issues/49)) ([e071682](https://github.com/MustardSeedNetworks/foundation/commit/e071682d882b2d57dd28156b145c3a39f847275c))
* **main:** release 0.5.11 ([#51](https://github.com/MustardSeedNetworks/foundation/issues/51)) ([205f036](https://github.com/MustardSeedNetworks/foundation/commit/205f0365d7d562c72117268b6cac9a8171c50570))
* **main:** release 0.5.12 ([#53](https://github.com/MustardSeedNetworks/foundation/issues/53)) ([fa42800](https://github.com/MustardSeedNetworks/foundation/commit/fa4280070a6478223ceb1fb6b0b14f56403c8ba1))
* **main:** release 0.5.13 ([#55](https://github.com/MustardSeedNetworks/foundation/issues/55)) ([ab277f3](https://github.com/MustardSeedNetworks/foundation/commit/ab277f3677c4206ca4c2362d916a02f5386e2359))
* **main:** release 0.5.14 ([#58](https://github.com/MustardSeedNetworks/foundation/issues/58)) ([ec69755](https://github.com/MustardSeedNetworks/foundation/commit/ec69755f294a9e5a4fd277d49a0d7dce3c803616))
* **main:** release 0.5.15 ([#59](https://github.com/MustardSeedNetworks/foundation/issues/59)) ([43882ea](https://github.com/MustardSeedNetworks/foundation/commit/43882ea077581e55ac971c56e8726c1837faf90b))
* **main:** release 0.5.16 ([#61](https://github.com/MustardSeedNetworks/foundation/issues/61)) ([d91a967](https://github.com/MustardSeedNetworks/foundation/commit/d91a9673e10df61b8e57e8455cb3dc705143a4fc))
* **main:** release 0.5.17 ([#63](https://github.com/MustardSeedNetworks/foundation/issues/63)) ([4143018](https://github.com/MustardSeedNetworks/foundation/commit/41430186bec27a902fdfb653b8aa6889eac7f4c6))
* **main:** release 0.5.18 ([#66](https://github.com/MustardSeedNetworks/foundation/issues/66)) ([2784e60](https://github.com/MustardSeedNetworks/foundation/commit/2784e6099851cf66d2a60e8ce172b0d3afe35a28))
* **main:** release 0.5.19 ([#68](https://github.com/MustardSeedNetworks/foundation/issues/68)) ([ad02b29](https://github.com/MustardSeedNetworks/foundation/commit/ad02b29639afdb9d25994974d2a9ce70d6186dcd))
* **main:** release 0.5.20 ([#73](https://github.com/MustardSeedNetworks/foundation/issues/73)) ([5fc85a9](https://github.com/MustardSeedNetworks/foundation/commit/5fc85a9b0761987a172458106fabe2d188c76112))
* **main:** release 0.5.21 ([#75](https://github.com/MustardSeedNetworks/foundation/issues/75)) ([26d9899](https://github.com/MustardSeedNetworks/foundation/commit/26d9899874c68f2345eb7a09c013da69913b2c36))
* **main:** release 0.5.3 ([832e0b8](https://github.com/MustardSeedNetworks/foundation/commit/832e0b8dea40fc791de6573d99b387df807fabd9))
* **main:** release 0.5.3 ([ae32199](https://github.com/MustardSeedNetworks/foundation/commit/ae32199120bf5407d82e594357fea3e0ac31b7a9))
* **main:** release 0.5.4 ([#25](https://github.com/MustardSeedNetworks/foundation/issues/25)) ([5e30b6d](https://github.com/MustardSeedNetworks/foundation/commit/5e30b6d82fa1a37e32b38997973bb534751b3080))
* **main:** release 0.5.5 ([#28](https://github.com/MustardSeedNetworks/foundation/issues/28)) ([9d1f709](https://github.com/MustardSeedNetworks/foundation/commit/9d1f7090a2ecb3bcb28ff62f86509b0e01808792))
* **main:** release 0.5.6 ([#31](https://github.com/MustardSeedNetworks/foundation/issues/31)) ([0b7f4f0](https://github.com/MustardSeedNetworks/foundation/commit/0b7f4f033dca19779b172543417f9b8093170a44))
* **main:** release 0.5.7 ([#38](https://github.com/MustardSeedNetworks/foundation/issues/38)) ([9945e91](https://github.com/MustardSeedNetworks/foundation/commit/9945e913e8cd68a143ae38633bc0ce72ba7877b6))
* **main:** release 0.5.8 ([#40](https://github.com/MustardSeedNetworks/foundation/issues/40)) ([3503823](https://github.com/MustardSeedNetworks/foundation/commit/3503823ee3f9f517655c470d736cc8ffa9c65394))
* **main:** release 0.5.9 ([#43](https://github.com/MustardSeedNetworks/foundation/issues/43)) ([7e48f50](https://github.com/MustardSeedNetworks/foundation/commit/7e48f50e156aed665ee341557c5a8d64dad41842))
* **main:** release 0.6.0 ([#78](https://github.com/MustardSeedNetworks/foundation/issues/78)) ([912d6d0](https://github.com/MustardSeedNetworks/foundation/commit/912d6d0a3897716ababc7a6048a7051d5a3a40c7))
* **main:** release 0.6.1 ([#80](https://github.com/MustardSeedNetworks/foundation/issues/80)) ([8e7c45b](https://github.com/MustardSeedNetworks/foundation/commit/8e7c45bb51d707c397c4b042d7b0e92f9f2ccbb2))
* **main:** release 0.6.2 ([#83](https://github.com/MustardSeedNetworks/foundation/issues/83)) ([7510dbe](https://github.com/MustardSeedNetworks/foundation/commit/7510dbefbdb088eab93c8b4cfcc3a66ad9814b2f))
* **main:** release 0.6.3 ([#86](https://github.com/MustardSeedNetworks/foundation/issues/86)) ([392286b](https://github.com/MustardSeedNetworks/foundation/commit/392286b07157b5ea89c5f01d2a5d07be9b34ae62))
* **main:** release 0.7.0 ([#89](https://github.com/MustardSeedNetworks/foundation/issues/89)) ([94dcdd8](https://github.com/MustardSeedNetworks/foundation/commit/94dcdd885cdbc0532f6905423e70ca1a7cdbb85c))
* **main:** release 0.7.1 ([#94](https://github.com/MustardSeedNetworks/foundation/issues/94)) ([0719ec8](https://github.com/MustardSeedNetworks/foundation/commit/0719ec8fde2c011c5e3b15dcb93e6c712c8d1ba5))
* **main:** release 0.7.10 ([#118](https://github.com/MustardSeedNetworks/foundation/issues/118)) ([8571157](https://github.com/MustardSeedNetworks/foundation/commit/8571157507762f22cdd986ee996c66d4d0cd2386))
* **main:** release 0.7.2 ([#96](https://github.com/MustardSeedNetworks/foundation/issues/96)) ([409bc1e](https://github.com/MustardSeedNetworks/foundation/commit/409bc1e514bfc9eb2a8d67449b2c75ce24a573fd))
* **main:** release 0.7.3 ([#99](https://github.com/MustardSeedNetworks/foundation/issues/99)) ([e08d93a](https://github.com/MustardSeedNetworks/foundation/commit/e08d93a9fa1c1b311ad82117820b5452d7edcc89))
* **main:** release 0.7.4 ([#101](https://github.com/MustardSeedNetworks/foundation/issues/101)) ([c642083](https://github.com/MustardSeedNetworks/foundation/commit/c6420838bf7518064d93737a1550a773e7798e33))
* **main:** release 0.7.5 ([#113](https://github.com/MustardSeedNetworks/foundation/issues/113)) ([aef4411](https://github.com/MustardSeedNetworks/foundation/commit/aef4411e29aa62234734fd035660f70234bdcec2))
* **main:** release 0.7.6 ([#114](https://github.com/MustardSeedNetworks/foundation/issues/114)) ([7165126](https://github.com/MustardSeedNetworks/foundation/commit/7165126d6301a79174f4f9326f0b73506c6527f9))
* **main:** release 0.7.7 ([#115](https://github.com/MustardSeedNetworks/foundation/issues/115)) ([a5512cf](https://github.com/MustardSeedNetworks/foundation/commit/a5512cfc73c80011b877e7d94ec679dbb4009b5a))
* **main:** release 0.7.8 ([#116](https://github.com/MustardSeedNetworks/foundation/issues/116)) ([293943c](https://github.com/MustardSeedNetworks/foundation/commit/293943c4591876dabb473d7d6c1afafce24e0cca))
* **main:** release 0.7.9 ([#117](https://github.com/MustardSeedNetworks/foundation/issues/117)) ([0079a9c](https://github.com/MustardSeedNetworks/foundation/commit/0079a9c104955d7fd20e73cc465e91c9358c631f))
* **main:** release 0.8.0 ([#120](https://github.com/MustardSeedNetworks/foundation/issues/120)) ([9bc1267](https://github.com/MustardSeedNetworks/foundation/commit/9bc12674f8d3125aea95bdde14974d0517ff49c7))
* **main:** release 0.9.0 ([#122](https://github.com/MustardSeedNetworks/foundation/issues/122)) ([4677a41](https://github.com/MustardSeedNetworks/foundation/commit/4677a41c6a5f2faeb917b454c9c76d4f3ae56b6e))
* **main:** release 0.9.1 ([#126](https://github.com/MustardSeedNetworks/foundation/issues/126)) ([230f11a](https://github.com/MustardSeedNetworks/foundation/commit/230f11aa62e6387ed980c9b20f0846fc982a0635))
* **main:** release 0.9.2 ([#128](https://github.com/MustardSeedNetworks/foundation/issues/128)) ([854ace3](https://github.com/MustardSeedNetworks/foundation/commit/854ace3f542456abf29ca4e86ceb19f191118e5a))
* **main:** release 0.9.3 ([#129](https://github.com/MustardSeedNetworks/foundation/issues/129)) ([b1d3547](https://github.com/MustardSeedNetworks/foundation/commit/b1d35476fbc272526cd8ef6c3c0f3fedbd023607))
* **main:** release 0.9.4 ([#130](https://github.com/MustardSeedNetworks/foundation/issues/130)) ([7697313](https://github.com/MustardSeedNetworks/foundation/commit/7697313572df2e13137875b9b2b0ce74052e430e))
* onboard Renovate with the fleet preset ([#93](https://github.com/MustardSeedNetworks/foundation/issues/93)) ([300981e](https://github.com/MustardSeedNetworks/foundation/commit/300981e57c6fc8b59eece1a792b733b63767f1eb)), closes [#92](https://github.com/MustardSeedNetworks/foundation/issues/92)
* release main ([#141](https://github.com/MustardSeedNetworks/foundation/issues/141)) ([0d56e58](https://github.com/MustardSeedNetworks/foundation/commit/0d56e58b10a7da7960fd86b02b4f72a1362b94f6))
* **release:** bump minor for feat: while below 1.0 ([#85](https://github.com/MustardSeedNetworks/foundation/issues/85)) ([6deee65](https://github.com/MustardSeedNetworks/foundation/commit/6deee651caa0c1511d7f318d327271aa323fc770)), closes [#84](https://github.com/MustardSeedNetworks/foundation/issues/84)

## [0.12.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.11.0...v0.12.0) (2026-10-17)


### Features

* prepare independent auth UI releases ([#91](https://github.com/MustardSeedNetworks/foundation/issues/91)) ([3cd7291](https://github.com/MustardSeedNetworks/foundation/commit/3cd72919eb520090cdf981df8b7595ad473b0743))


### Continuous Integration

* wire the fleet process workflows foundation lacks (F-2 slice 1) ([#124](https://github.com/MustardSeedNetworks/foundation/issues/124)) ([93655a3](https://github.com/MustardSeedNetworks/foundation/commit/93655a3a657faf2e74853f11d5b574d9e7c17ef6))


### Miscellaneous

* **deps:** update actions/checkout action to v7.0.1 ([#140](https://github.com/MustardSeedNetworks/foundation/issues/140)) ([cd9392d](https://github.com/MustardSeedNetworks/foundation/commit/cd9392d4df5b6782abf83aa5670dc928c9824e5f))

## [0.11.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.10.0...v0.11.0) (2026-10-17)


### Features

* **corebluetooth:** bind CoreBluetooth for LE scanning on macOS ([#138](https://github.com/MustardSeedNetworks/foundation/issues/138)) ([40263cd](https://github.com/MustardSeedNetworks/foundation/commit/40263cdc6b70ea56ecd9651cef246b84b25cc2c3)), closes [#137](https://github.com/MustardSeedNetworks/foundation/issues/137)

## [0.10.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.9.4...v0.10.0) (2026-10-17)


### Features

* **release:** verify release artifacts for in-place updates ([#135](https://github.com/MustardSeedNetworks/foundation/issues/135)) ([6f00869](https://github.com/MustardSeedNetworks/foundation/commit/6f00869ad809685de0474bf3ab4e0a55daa145c9))

## [0.9.4](https://github.com/MustardSeedNetworks/foundation/compare/v0.9.3...v0.9.4) (2026-10-16)


### Miscellaneous

* **deps:** lock file maintenance ([#119](https://github.com/MustardSeedNetworks/foundation/issues/119)) ([4512dad](https://github.com/MustardSeedNetworks/foundation/commit/4512dad90aced8ec55717ee3c7d96cfc0726cf32))

## [0.9.3](https://github.com/MustardSeedNetworks/foundation/compare/v0.9.2...v0.9.3) (2026-10-16)


### Miscellaneous

* **deps:** update frontend toolchain to v5 ([#105](https://github.com/MustardSeedNetworks/foundation/issues/105)) ([fbae398](https://github.com/MustardSeedNetworks/foundation/commit/fbae39819f0614d69bd86a96c41b0edbc6b328ba))

## [0.9.2](https://github.com/MustardSeedNetworks/foundation/compare/v0.9.1...v0.9.2) (2026-10-16)


### Continuous Integration

* gate unchanged paths and set job timeouts ([#127](https://github.com/MustardSeedNetworks/foundation/issues/127)) ([0cff0c8](https://github.com/MustardSeedNetworks/foundation/commit/0cff0c83dedec8b4b69be16aa0f155cdc92b9cd6))

## [0.9.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.9.0...v0.9.1) (2026-10-16)


### Continuous Integration

* add the governance files fleet conformance requires (F-2 slice 2b) ([#125](https://github.com/MustardSeedNetworks/foundation/issues/125)) ([b7a829b](https://github.com/MustardSeedNetworks/foundation/commit/b7a829bd0f4a319be9058f8b72a97497fd33fdb2))

## [0.9.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.8.0...v0.9.0) (2026-10-15)


### ⚠ BREAKING CHANGES

* **license:** the Linux fingerprint changes, so licences bound to a Linux host must be re-issued, and a host or container without /etc/machine-id cannot activate (owner decision on #108, pre-1.0, no compat path).

### Bug Fixes

* **license:** identify a Linux host by its machine ID and fail without one ([#121](https://github.com/MustardSeedNetworks/foundation/issues/121)) ([07a8f75](https://github.com/MustardSeedNetworks/foundation/commit/07a8f757bb9f4ae054de49a0745e33f2ba50c62b)), closes [#108](https://github.com/MustardSeedNetworks/foundation/issues/108)

## [0.8.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.7.10...v0.8.0) (2026-10-15)


### ⚠ BREAKING CHANGES

* **license:** the darwin fingerprint changes, so licences bound to a Mac must be re-issued (owner decision on #108, pre-1.0, no compat path).

### Bug Fixes

* **license:** identify a Mac by IOPlatformUUID and fail on a failed probe ([#110](https://github.com/MustardSeedNetworks/foundation/issues/110)) ([e881c3a](https://github.com/MustardSeedNetworks/foundation/commit/e881c3a7ab8411d9b1895427565c728402a7ef06))

## [0.7.10](https://github.com/MustardSeedNetworks/foundation/compare/v0.7.9...v0.7.10) (2026-10-15)


### Miscellaneous

* **deps:** lock file maintenance ([#106](https://github.com/MustardSeedNetworks/foundation/issues/106)) ([3737863](https://github.com/MustardSeedNetworks/foundation/commit/3737863963430eb645c9674156b83aa3cb842c9f))

## [0.7.9](https://github.com/MustardSeedNetworks/foundation/compare/v0.7.8...v0.7.9) (2026-10-15)


### Miscellaneous

* **deps:** update npm to v12.2.0 ([#104](https://github.com/MustardSeedNetworks/foundation/issues/104)) ([8e34263](https://github.com/MustardSeedNetworks/foundation/commit/8e3426392422bf7e69afaa174e01d7ab01ee16d9))

## [0.7.8](https://github.com/MustardSeedNetworks/foundation/compare/v0.7.7...v0.7.8) (2026-10-15)


### Bug Fixes

* **deps:** update module golang.org/x/sys to v0.49.0 ([#109](https://github.com/MustardSeedNetworks/foundation/issues/109)) ([e1e3e99](https://github.com/MustardSeedNetworks/foundation/commit/e1e3e994a6932e71dddde70a999347f5c016daf3))

## [0.7.7](https://github.com/MustardSeedNetworks/foundation/compare/v0.7.6...v0.7.7) (2026-10-15)


### Miscellaneous

* **deps:** update github actions ([#103](https://github.com/MustardSeedNetworks/foundation/issues/103)) ([6d235b7](https://github.com/MustardSeedNetworks/foundation/commit/6d235b731d66a4262fb178d6e02ac9599e0ff390))

## [0.7.6](https://github.com/MustardSeedNetworks/foundation/compare/v0.7.5...v0.7.6) (2026-10-15)


### Miscellaneous

* **deps:** update frontend toolchain ([#102](https://github.com/MustardSeedNetworks/foundation/issues/102)) ([c57f880](https://github.com/MustardSeedNetworks/foundation/commit/c57f880b9496b01556826b2b61572d5cf529a484))

## [0.7.5](https://github.com/MustardSeedNetworks/foundation/compare/v0.7.4...v0.7.5) (2026-10-15)


### Bug Fixes

* **deps:** build with Go 1.27.2 and source-map-js 1.2.2 ([#112](https://github.com/MustardSeedNetworks/foundation/issues/112)) ([b6f2786](https://github.com/MustardSeedNetworks/foundation/commit/b6f27867addddb9cd1eab8b0be0f414d6a5244da)), closes [#111](https://github.com/MustardSeedNetworks/foundation/issues/111)

## [0.7.4](https://github.com/MustardSeedNetworks/foundation/compare/v0.7.3...v0.7.4) (2026-10-04)


### Bug Fixes

* **license:** adopt a new activation state only once it is saved ([#100](https://github.com/MustardSeedNetworks/foundation/issues/100)) ([52bbd60](https://github.com/MustardSeedNetworks/foundation/commit/52bbd60c9aa5d91747275d63951d337d5023041f)), closes [#41](https://github.com/MustardSeedNetworks/foundation/issues/41)

## [0.7.3](https://github.com/MustardSeedNetworks/foundation/compare/v0.7.2...v0.7.3) (2026-10-04)


### Continuous Integration

* pin the license gate to the release that excludes the project itself ([#98](https://github.com/MustardSeedNetworks/foundation/issues/98)) ([5e286ec](https://github.com/MustardSeedNetworks/foundation/commit/5e286ecdc9b69cdadea0cfc353eb9c9640824f94))

## [0.7.2](https://github.com/MustardSeedNetworks/foundation/compare/v0.7.1...v0.7.2) (2026-10-02)


### Documentation

* **license:** name foundation as the Licensed Work ([#95](https://github.com/MustardSeedNetworks/foundation/issues/95)) ([161ff8f](https://github.com/MustardSeedNetworks/foundation/commit/161ff8f987d9380ce744ace12a53d3a2b08753ae))

## [0.7.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.7.0...v0.7.1) (2026-09-30)


### Miscellaneous

* onboard Renovate with the fleet preset ([#93](https://github.com/MustardSeedNetworks/foundation/issues/93)) ([300981e](https://github.com/MustardSeedNetworks/foundation/commit/300981e57c6fc8b59eece1a792b733b63767f1eb)), closes [#92](https://github.com/MustardSeedNetworks/foundation/issues/92)

## [0.7.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.6.3...v0.7.0) (2026-09-27)


### Features

* **ui:** bootstrap shared authentication package ([#88](https://github.com/MustardSeedNetworks/foundation/issues/88)) ([e21098e](https://github.com/MustardSeedNetworks/foundation/commit/e21098ec5b82149c1bb479b2987f6c44b2f1d961))

## [0.6.3](https://github.com/MustardSeedNetworks/foundation/compare/v0.6.2...v0.6.3) (2026-09-26)


### Miscellaneous

* **release:** bump minor for feat: while below 1.0 ([#85](https://github.com/MustardSeedNetworks/foundation/issues/85)) ([6deee65](https://github.com/MustardSeedNetworks/foundation/commit/6deee651caa0c1511d7f318d327271aa323fc770)), closes [#84](https://github.com/MustardSeedNetworks/foundation/issues/84)

## [0.6.2](https://github.com/MustardSeedNetworks/foundation/compare/v0.6.1...v0.6.2) (2026-09-26)


### Miscellaneous

* bump toolchain to Go 1.27.1, golangci-lint 2.14.0, zizmor 1.30.1 ([#82](https://github.com/MustardSeedNetworks/foundation/issues/82)) ([475c851](https://github.com/MustardSeedNetworks/foundation/commit/475c8514d46648e0e8f9e8410b81ebd8785302d6))

## [0.6.1](https://github.com/MustardSeedNetworks/foundation/compare/v0.6.0...v0.6.1) (2026-09-25)


### Bug Fixes

* **route:** stop check-route-policy.sh flagging slog.Handler.Handle ([#79](https://github.com/MustardSeedNetworks/foundation/issues/79)) ([94642ae](https://github.com/MustardSeedNetworks/foundation/commit/94642ae828a21a14e563edb00fd776867ef89220)), closes [#70](https://github.com/MustardSeedNetworks/foundation/issues/70)

## [0.6.0](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.21...v0.6.0) (2026-09-25)


### ⚠ BREAKING CHANGES

* **httpserver:** EnsureCertificate takes a *slog.Logger as its first argument.

### Bug Fixes

* **httpserver:** log every self-signed certificate EnsureCertificate writes ([#77](https://github.com/MustardSeedNetworks/foundation/issues/77)) ([532a255](https://github.com/MustardSeedNetworks/foundation/commit/532a25529448f0541fa0be102922fd788b619a91)), closes [#76](https://github.com/MustardSeedNetworks/foundation/issues/76)

## [0.5.21](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.20...v0.5.21) (2026-09-25)


### Bug Fixes

* **httpserver:** advertise h2 and http/1.1 over ALPN in Listen ([#74](https://github.com/MustardSeedNetworks/foundation/issues/74)) ([38f12fc](https://github.com/MustardSeedNetworks/foundation/commit/38f12fc30a36317449e25c495bad50f94ef4ca56)), closes [#69](https://github.com/MustardSeedNetworks/foundation/issues/69)

## [0.5.20](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.19...v0.5.20) (2026-09-25)


### Features

* **csrf:** let a product derive the CSRF session key ([#72](https://github.com/MustardSeedNetworks/foundation/issues/72)) ([5b93580](https://github.com/MustardSeedNetworks/foundation/commit/5b935801bd84a84970e005857c008c146c4c46fb)), closes [#71](https://github.com/MustardSeedNetworks/foundation/issues/71)

## [0.5.19](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.18...v0.5.19) (2026-09-23)


### Documentation

* README and ADR-0001 stop saying NIAC imports pkg/license ([#67](https://github.com/MustardSeedNetworks/foundation/issues/67)) ([c18ddb1](https://github.com/MustardSeedNetworks/foundation/commit/c18ddb1b75a67bf21c84e95451843d3e1906b52d)), closes [#35](https://github.com/MustardSeedNetworks/foundation/issues/35)

## [0.5.18](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.17...v0.5.18) (2026-09-23)


### Continuous Integration

* gate foundation on the fleet license check ([#65](https://github.com/MustardSeedNetworks/foundation/issues/65)) ([d9ba874](https://github.com/MustardSeedNetworks/foundation/commit/d9ba87434d87cf7fcad828d2de411266fff7c131))

## [0.5.17](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.16...v0.5.17) (2026-09-23)


### Features

* **passkey:** preserve complete credential records ([#62](https://github.com/MustardSeedNetworks/foundation/issues/62)) ([7e27aa3](https://github.com/MustardSeedNetworks/foundation/commit/7e27aa3773df72fa63cad9b021c5c32504d22dbc))

## [0.5.16](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.15...v0.5.16) (2026-09-23)


### Features

* **route:** shared route registrar, canonical order and OpenAPI emitter ([#60](https://github.com/MustardSeedNetworks/foundation/issues/60)) ([c50afad](https://github.com/MustardSeedNetworks/foundation/commit/c50afadb03faea9b37a2cb3bd765b7f394e42361))

## [0.5.15](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.14...v0.5.15) (2026-09-23)


### Features

* **password:** share bounded offline hashing ([#57](https://github.com/MustardSeedNetworks/foundation/issues/57)) ([c336f59](https://github.com/MustardSeedNetworks/foundation/commit/c336f59aeb2d4c79c7da309d2f6b1b038e987b91))

## [0.5.14](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.13...v0.5.14) (2026-09-23)


### Features

* **passkey:** bind single-use browser ceremonies ([#56](https://github.com/MustardSeedNetworks/foundation/issues/56)) ([3093c8a](https://github.com/MustardSeedNetworks/foundation/commit/3093c8aa854430d67964877e92a4b0a3da90cd9e))

## [0.5.13](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.12...v0.5.13) (2026-09-23)


### Features

* **passkey:** enforce shared human sign-in policy ([#54](https://github.com/MustardSeedNetworks/foundation/issues/54)) ([d80f00d](https://github.com/MustardSeedNetworks/foundation/commit/d80f00d6e7652f12d3a5f988ec8a1d2c1fa5ab3b))

## [0.5.12](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.11...v0.5.12) (2026-09-18)


### Features

* **httpserver:** one TLS listener, port fallback and same-port plaintext redirect ([#52](https://github.com/MustardSeedNetworks/foundation/issues/52)) ([f15d5dd](https://github.com/MustardSeedNetworks/foundation/commit/f15d5dd7cb9a7cd00d01e5995f72e795a896ccad))

## [0.5.11](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.10...v0.5.11) (2026-09-18)


### Features

* **supervise:** named workers with panic recovery and ordered stop ([#50](https://github.com/MustardSeedNetworks/foundation/issues/50)) ([9ff504c](https://github.com/MustardSeedNetworks/foundation/commit/9ff504cc2c664d9fd2c7c9c844a8f4f5e89a0e5e)), closes [#47](https://github.com/MustardSeedNetworks/foundation/issues/47)

## [0.5.10](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.9...v0.5.10) (2026-09-17)


### Features

* **instance:** single-instance lock keyed on the data directory ([#48](https://github.com/MustardSeedNetworks/foundation/issues/48)) ([0886b50](https://github.com/MustardSeedNetworks/foundation/commit/0886b50e764fa9cfd1415f5f9c2e55bc05a906da)), closes [#46](https://github.com/MustardSeedNetworks/foundation/issues/46)

## [0.5.9](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.8...v0.5.9) (2026-09-16)


### Bug Fixes

* **license:** bind persisted activation state to its signature ([#42](https://github.com/MustardSeedNetworks/foundation/issues/42)) ([c6c8c3b](https://github.com/MustardSeedNetworks/foundation/commit/c6c8c3b401e2aec65780e87e367fb72a74ef1c67)), closes [#34](https://github.com/MustardSeedNetworks/foundation/issues/34)

## [0.5.8](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.7...v0.5.8) (2026-09-16)


### Bug Fixes

* **license:** classify how activation state loaded and fail closed ([#39](https://github.com/MustardSeedNetworks/foundation/issues/39)) ([859038b](https://github.com/MustardSeedNetworks/foundation/commit/859038b392ae88f7de802624f0c9e987900f4ed9)), closes [#33](https://github.com/MustardSeedNetworks/foundation/issues/33)

## [0.5.7](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.6...v0.5.7) (2026-09-16)


### Bug Fixes

* **license:** persist the token's own expiry on activation ([#37](https://github.com/MustardSeedNetworks/foundation/issues/37)) ([ea07e8a](https://github.com/MustardSeedNetworks/foundation/commit/ea07e8a06d8b96b6d5927f6fcad5b7db9fba376f)), closes [#32](https://github.com/MustardSeedNetworks/foundation/issues/32)

## [0.5.6](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.5...v0.5.6) (2026-09-15)


### Documentation

* **adr:** record the decision to hold the fleet's licence and CSRF core here ([#30](https://github.com/MustardSeedNetworks/foundation/issues/30)) ([09969c1](https://github.com/MustardSeedNetworks/foundation/commit/09969c15a8f0384c4a10aeb7d11e6ff1da72a3e4))

## [0.5.5](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.4...v0.5.5) (2026-09-05)


### Continuous Integration

* give release-please's gh calls a repository ([#27](https://github.com/MustardSeedNetworks/foundation/issues/27)) ([844d077](https://github.com/MustardSeedNetworks/foundation/commit/844d07732e7bd66e874bb4eb3c5b6ddbc7f61e99)), closes [#26](https://github.com/MustardSeedNetworks/foundation/issues/26)

## [0.5.4](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.3...v0.5.4) (2026-09-05)


### Continuous Integration

* arm auto-merge on the release PR ([#24](https://github.com/MustardSeedNetworks/foundation/issues/24)) ([6fbcb1b](https://github.com/MustardSeedNetworks/foundation/commit/6fbcb1bc96d03cc003bd05c479d69163658f47eb)), closes [#23](https://github.com/MustardSeedNetworks/foundation/issues/23)

## [0.5.3](https://github.com/MustardSeedNetworks/foundation/compare/v0.5.2...v0.5.3) (2026-09-04)


### Continuous Integration

* add CodeQL analysis and gate on its open alerts ([#21](https://github.com/MustardSeedNetworks/foundation/issues/21)) ([145a1c5](https://github.com/MustardSeedNetworks/foundation/commit/145a1c585dc1736c188a5e0064ce8bf5ceafa090)), closes [#20](https://github.com/MustardSeedNetworks/foundation/issues/20)
* automate releases with release-please ([#19](https://github.com/MustardSeedNetworks/foundation/issues/19)) ([24e88d4](https://github.com/MustardSeedNetworks/foundation/commit/24e88d45c2ad9fd24bbd103db96ac9cd0836b2d6)), closes [#18](https://github.com/MustardSeedNetworks/foundation/issues/18)
* give main pushes their own concurrency group ([#17](https://github.com/MustardSeedNetworks/foundation/issues/17)) ([b2bf510](https://github.com/MustardSeedNetworks/foundation/commit/b2bf510deb3ba2e2630844a01ee3799f0a5da460)), closes [#16](https://github.com/MustardSeedNetworks/foundation/issues/16)
* give the shared security core the gates its consumers already have ([#15](https://github.com/MustardSeedNetworks/foundation/issues/15)) ([4dcf1a9](https://github.com/MustardSeedNetworks/foundation/commit/4dcf1a9a538e5c25819b63d14c5d8f202c661217)), closes [#14](https://github.com/MustardSeedNetworks/foundation/issues/14)
