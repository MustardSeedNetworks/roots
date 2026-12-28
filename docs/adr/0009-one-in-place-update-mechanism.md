# ADR 0009 — One in-place update mechanism

**Status:** Accepted
**Date:** 2026-12-14

## Context

Stem built in-place updates first (STM-21, stem ADR-0012): verification in
`pkg/release`, and the install table, state copy, rollback, run lock and
opt-in file in stem's own `internal/update`. On 2026-12-14 the owner brought
Seed's S-U1 and NIAC's U1 into v1.0 (msn-owner-decisions §34) and asked for
more than stem built:

- an update-available notice in the UI, with the version, a release-notes
  link and an Install button for administrators;
- automatic install as its own opt-in, separate from checking;
- macOS, Linux and Windows covered.

Three products needing one mechanism is the foundation-first rule's case for
moving it here.

## Decision

`pkg/update` holds the mechanism. A product supplies a `Product` (name,
repository, launchd label, macOS binary path, Windows service name), decides
what holds the run lock, and reads its own health. Everything else is shared.

**On by default, automatic install opt-in (FR-F4, §36, 2026-12-19).**
`update.json` in the data directory holds a `mode`, `off`, `check` (look for a
newer release and show it with its changelog) or `automatic` (also install it
unattended), plus the source. A missing file is the shipped default, `check`
from GitHub; an empty or unknown mode is refused, so settings left by a failed
read call out nowhere. The first-run wizard records the operator's choice
(`setupcode.CompleteRequest.Updates`, persisted by `update.SaveSetupChoice`
before the install is marked claimed). While the mode is `off` no part of the
product makes an update request: the daemon's `Checker` returns `ErrCheckOff`
before resolving a source, and the verb's `Due` decides from the data
directory alone. (Until 2026-12-19 both opt-ins shipped off.)

**No callout before setup (FR-F1, 2026-12-19).** Every update connection also
passes `update.CalloutGate` (`pkg/callout`), which stays closed until the
product reports first-run setup complete. The gate wraps the transport, so it
holds at the dialer: `NewChecker` requires the product's setup predicate
and builds its client over the gate, `Due` requires the same predicate, and the
verb's release source is built over the gate's transport, so the default of
`check` never calls out before the wizard finishes.

**Operator rollback (FR-F4, 2026-12-19).** After a successful update the verb
keeps one rollback point near the data directory, in a directory only it
can write: the previous release's verified artifact and proofs, the new
release's (so a failed rollback can go forward again), and the state copy
taken before the update. It publishes `update-rollback.json` in the data
directory for the UI. A `Request{Action: "rollback"}` names the version the
administrator was shown, and is refused if another one is kept. The
verb restores only its own point, re-verifies both artifacts offline before
it stops the service, and installs the previous release on the state it last
ran on, so anything saved since the update is discarded, except the update
mode, which keeps its current value. On Windows the staging directory and the
rollback point are `pkg/securedir` trees that take nothing from
`%ProgramData%`'s ACL, and the state copy keeps each protected file's own
access control, so a rollback gives a TLS key back as it was (roots#524).
The rollback runs
under the run lock and calls out nowhere, so `Due` runs it whatever the
callout gate says. The release it replaced is then held: an automatic run
skips it (`ErrHeld`) and only an administrator's install request reinstalls
it.

**An undone update is held (2026-12-23).** A release whose update failed here and
was undone is held like one that an administrator rolled back: automatic runs would
otherwise repeat the copy, the two stops and the failure every night. A newer
release is installed, and so is this one on request; either ends the hold. A
failure before the new release was put on, a download that does not verify say, holds
nothing. The verb goes by a record in the rollback directory, written before the
undoing starts so that a power cut does not lose the reason, and ignores one that
anyone else could have written or that it cannot read. The next update removes such a
record, with a warning. If the updater runs as another user than before, the records of
the first are ignored too: at worst the release is tried once more.

How long it holds depends on whose fault it can be:

- A release that did not get done with its start (`start_limit`, `start_silent`)
  waits for a newer one.
- After any other failure the machine may be at fault, a full disk or a port in use
  say. An automatic run tries the release once more after 7 days, and if that fails
  too, holds it for another 7. It is held from the start of that attempt, so one that
  is cut off counts as well.
  A release that crashes without an answer cannot be told from a port in use, so it is
  tried again as well: one short interruption a week at most, and it is undone.
- If the date is further off than 7 days, the clock was ahead when it was written, or is
  behind now, as on a machine without a clock of its own that has just started. The hold
  then ends 7 days after a run first finds that, unless the clock is put right before:
  from then on the date counts again. So a wrong clock neither holds a release for longer
  nor has it tried at every start. If the new end cannot be saved, a full disk say, each
  run starts the 7 days again and logs a warning, and Install still works.

**Room to undo an update (2026-12-24).** Undoing takes two copies of the data beside the
one to go back to: the live data is kept, and the old data is made ready beside it. Three
times the data as it is, 256 MB for the packages and the logs, and 128 MB for going back,
are asked for before anything is downloaded or stopped. How much bigger the new release makes the data, only
that knows. So the updater leaves word in the data directory of what it holds
(`update-undo-room.json`), and a release calls `Product.CheckUndoRoom` before it changes
the format of its data. If the undoing would not fit, the release says so
(`RefuseForRoom`), changes nothing and ends,
the updater puts the old one back at once, and the cause is `no_room`. The error and
`UndoneUpdate.Room` say how much has to be free. That release is held until a run finds
that much, and more if the data has grown, and not for 7 days: a date says nothing about
the disk. An install on request is refused before it stops anything too, and the error
names the package installed by hand as the way past a wrong figure. A rollback asks for
its copies only, without the 384 MB: a full disk must not bar the way back. Once there is
room and it is tried again, any other failure holds it by the rules above.

The data can be on a disk of its own, and too little room there made the new release fail
with a full disk and be held for 7 days (until 2026-12-26). `CheckUndoRoom` now asks for
that disk as well: for what the release makes of the data, and the 256 MB beside it. On one
disk the first figure covers this one. The refusal has a file of its own
(`update-no-data-room.json`): the updater of an earlier release would take it for one about
the other disk, find room there and stop the service every night. It does not see that file,
and holds the update for 7 days as before. The updater takes the path from its own settings,
not from the service, and waits for room on that disk. The cause is `no_data_room`, which
earlier releases read as `failed`, and `UndoneUpdate.RoomPlace` names the directory. A disk
that cannot be measured is no refusal for room, but as for the updater's own disk, the
change is not made then either.

Only the first start of the new release can refuse. A package or the updater may start one
that has failed again, and that start can find the disk full because of the first. So the
first that asks leaves a mark with its version (`update-room-asked.json`), which is on the
disk before it gets an answer, and the refusal of another start is not recorded. A power cut in between errs towards a hold of 7 days. Like the
updater's other files there, the mark belongs in no backup.

**A release says when it first answers (F-186, 2026-12-25).** After a power cut the updater
cannot know by itself whether anybody has worked with the new release's data, and leaves
them alone if it has no room for a copy. So it writes a mark into the data directory before
it installs the release (`update-unanswered.json`), and the release takes it back before it
serves (`Product.Answering`, which `httpserver.Start` calls). While the mark is there, the
older data may go back without a copy, once what goes back has been compared with what was
kept. Only a full disk excuses the copy, no other error. An absent, empty or damaged mark
says that people may have worked with the data, and it counts only while the new release is
the one installed. It is written first, not later, because a full disk would refuse a later
one, and its absence would then say the wrong thing.

Nothing keeps a service from starting while an updater works on its data, so the mark is the
lock as well. Both sides take it by renaming it, and only one rename succeeds:

- The release renames it to `update-answered.json`, flushes the directory and only then
  empties and removes it, which may fail on Linux and macOS. Windows cannot flush a
  directory, so there the file has to be emptied, which reaches the disk with the file. If a
  full disk refuses the new name, as APFS can, the release removes the mark instead, which
  only one side can do either. A full btrfs can refuse that as well. The release then does
  not serve, and the update is undone.
- The updater renames it to `update-undoing.json` before it copies the data that it will
  replace, and `CheckState` refuses from then on. Otherwise somebody could start the product
  by hand, save something and end it again while the data are copied, and that would be in no
  copy. If there is no mark, because the release has served or in a rollback, it writes an
  empty one, which says nothing about a release. Then it looks for a holder of the instance
  lock (`Updater.LockDir`), stops the service again if there is one, and only then copies and
  replaces the data. If a run ends before it has replaced them, it takes the file away again;
  after a cut the next run does. A full disk can refuse the file, on APFS
  even its new name, until the room for the undoing is given back. Then the updater writes it
  after that, still before it replaces anything, and replaces nothing if that fails too.
- A release that was let through before that and arrives when all is over finds no file at
  all. It remembers that there was a mark when it started, and does not serve. An updater
  that drops the mark while the data stay renames it to `update-answered.json` instead, so
  that such a release does serve. That file goes with the next start or the next update, and
  before any replacing of the data.
- After another cut, the mark goes back to the release if nothing was replaced yet. If
  something was, the undoing is finished. A cut while the data are copied leaves the service
  down until the next run, two minutes after the host starts, in a rollback too.
- The copy that an update makes first, to go back to, shuts nobody out, so that a cut there
  keeps no service down. Instead the updater looks at the instance lock's file before and
  after. Whoever takes the lock writes its record, so a process that started meanwhile shows
  even if it has ended. The copy is then made once more, and if that happens again the update
  does not begin (`in_use`).

A process that somebody started by hand does not end with the service. The updater waits up
to 10 minutes for it, once in a run: before an update copies the data, and before an undoing
or a rollback does, so that the copy has what the process saves until it ends. It holds no
mark meanwhile, and the log names the process at the start and at the end of the wait. The
wait ends 30 minutes after the run began at the latest: a host that ends the job after 65
minutes then leaves the 30 that a release may take to start. If the process still runs, the
updater replaces nothing and names it (`in_use`). The wait takes nothing down: the service
cannot run while another process has its instance lock. An update or a rollback that has not begun starts the
service again. An undoing leaves it stopped, and the next run finishes it, also after a cut
in the wait: the one two minutes after the host starts, the one at night, or one by hand.

The older data goes back even if the new release had begun to serve, as before. The outcome
then says that what was saved since the update began is in the copy, and in which folder. If
there was no room for a copy, the outcome and the log say from when on changes are lost.

This holds only if everything in the service that saves something starts after `Start` has
returned, listeners for data from outside included. A product takes its instance lock
before it calls `CheckState`. A command that runs as the service's account cannot see the
updater's folder, so `CheckFinished` goes by the data directory for it.

Before v1.0.0, an update from an earlier release may need a new installation or free disk
space. What stays open is data files that somebody copies in by hand.

**The room to go back is held (2026-12-25).** A figure can be wrong, and a release that
fills the disk took the room its undoing needed: the service stayed down until somebody
had freed some. So the updater holds that room in its own folder while the service still
runs: a file (`held-room`) that the file system allocates in full, as large as the data to
go back to and 128 MB. That folder is where the old data is made ready, on whichever disk
the data is. The 128 MB are for the old package, unpacked beside the new one, for what
`AfterRestore` writes (a database's log, say) and for the records. The new release can
fill the rest only, and fails earlier. The file goes when the old data is made ready, when
the update is on, and with the folder in every other case. An undoing that was cut short
holds the room again, if it can. The data can be on a disk of its own, and going back writes
its records there. So 4 MB are held in the data directory too (`update-held-room`), which no
copy of the data takes. `update-undo-room.json` says how much is held, and where that is
less, the release asks for that share too. The updater writes there that nothing is held
before it gives the room back, so that a release that starts after a cut in between does not
take the room for its own.

- If the room cannot be held because the disk is full, the update ends before it has
  touched the service. Some file systems promise none: ZFS, Btrfs or NTFS where they
  compress, and others that copy on write. If less is allocated than was asked for, that is
  logged (`update.room_not_held`), and it is as it was before.
- If the live data could not be kept, `AfterRestore` is given the live data itself, before
  anything replaces it. The hook only reads it, a database's write-ahead log included: it is
  the one copy of that data. Deleting it instead was turned down: a release that was never
  healthy may still have been used, and an account that was closed there must stay closed.
- On macOS, a snapshot that Time Machine takes on the same disk while the room is held may
  keep it from coming back when the file goes.
- An undoing that was cut short on a full disk may still need room to be freed, if the older
  data is live already: a later run does not know whether anybody has worked with it.
- If the disk is too full for the word that nothing is held any more, the room goes first and
  the word after it. That does not help data on a full disk of its own whose 4 MB are gone:
  the undoing then waits until somebody frees some there, and replaces nothing.

A figure below what is needed is asked for once more after `syncfs` on Linux, since btrfs
counts a deleted file as free only with its next transaction, up to half a minute later. If
that fails, the first figure counts and the log says so (`update.free_space_unsure`).

Something else can still fill the disk during an update.

A disk too slow, or a step that waits for something on the machine, can end as
`start_limit` or `start_silent` too. The updater cannot tell, and Install still works.

The UI reads a copy in the data directory (`LoadUndoneUpdate`): which release, when and
why, whether it is held now (`UndoneUpdate.Held`) and until when (`Until`, empty if it
waits for a newer release, or for room: then the cause is `no_room` or `no_data_room` and `Room` says how
much). Apart from that, a product goes by those two and does not work them out from the
cause. An automatic run that skips a held release writes that copy again and logs a
warning.

An update that was refused is not one that was undone, and is tried again. So is one
that was cut off before the new release was on: a power cut is no fault of the
release. But whatever cuts off two updates to a release in a row, within 7 days, may
do so every night, so the second one holds it (`cut_short`), on record before the
service is stopped. The installed program says whether the release was on: if that is
still the one from before, it was not, even if that one does not come up, because a
package that was cut off had removed its service, say. If the program does not answer,
the release had begun to serve, or an undoing had already put the data back, the update counts as `failed` unless
another cause is on record. The same goes for a Windows package that was not installed because
Windows Installer first undid an earlier installation that had been cut off: the
updater tells by the versions on record, which are then not what they were. It puts
back what ran before, says why, and the next run tries the release again. The wait for another copy of the product before an update does not count. Whoever runs the updater must give it time for three copies of the
data and twice `StartLimit`, or no limit at all.

The record goes when the release it names, or a later one, is installed, also by hand.

`Status.Cause` and `UndoneUpdate.Cause` say why from a closed list: `start_limit`,
`start_silent`, `cut_short`, `no_room`, `no_data_room`, `in_use`, and `failed` for the rest and for a value
that only another release knows. Only a status says `in_use`: another copy of the product,
started by hand, had the data, and `Status.Process` is its process. That holds no release
back, so the next automatic run tries the same one. A status can say `cut_short` after one cut, which holds nothing. A
product goes by these and never by the text of the error.

A status that is `held`, `rolled_back` or `failed` names in `To` the release that is
not on. If that is the one `LoadUndoneUpdate` names, it failed here; one that is held
otherwise was rolled back by an administrator.

The last lines the new release wrote to its log are kept too: from the systemd
journal of the unit, or on macOS from the product's log file (`Product.ServiceLog`)
and what launchd catches. They are what was written between the stop of the previous
release and the failure, and are added once the previous release is back, so going
back does not wait for them. An update that was cut off has none. Neither has
Windows, where a product's log can be in the data directory that going back
replaces.

They are plain text without control characters, and pass the product's redactor
(`CLI.Redact`) and stricter rules. No redaction is certain: a passphrase of words
gets through, and so can a line of a private key. What protects those is who sees
them. So the lines are not in the error, in the updater's log, in
`update-status.json` or in what `LoadUndoneUpdate` returns, which everybody who is
signed in may read. They have a file and a function of their own, `LoadUndoneLog`,
and a product answers with it only to somebody who may install updates. The file is
in the data directory because the service cannot read the record, which only root
can. `NeverExported` names it for a product's backups and support bundles, which
leave it out.

**A rollback never waits (2026-12-23).** It discards what was saved since the
update, so it must not run later, when nobody is looking. One asked for while a
run or another update is active, or that nothing took for five minutes, is dropped
and recorded as `rollback_refused`, which the UI shows. The scheduled run ends
with an error, except when a run or another update was active: then nothing is
broken. If nothing on the host starts the verb, the service drops the request with
`DropExpiredRollback` whenever it reports on updates. An install request still
waits. A rollback that was cut off is finished all the same. A service calls
`RaiseRequest` when its run ends, which raises only an install.

**An update that was cut off and cannot be read (2026-12-24).** Nothing can
finish it. `--settle`, and `--scheduled` with nothing else to do, end with an
error, and the status gives the reason until the folder is gone. A newer release
still installs over it, or it would keep a security fix away. That update neither
uses nor deletes what was left, and has its own copy to go back to. If what was
left is a rollback, no new rollback point is kept while it is there.

**The way back is kept across a power cut (2026-12-25).** Once an update is on, its
record becomes `keeping.json` and goes along until the staging directory is the
rollback point and is offered. A run that finds the record only finishes that. It
stops no service and changes no data, and the product can be removed without it. If
the way back cannot be kept, the log and the update's outcome say so.

**launchd gets its daemon back (2026-12-25).** A daemon that `launchctl bootout`
unloads is on record as `SIGTERMed` until it has ended, takes no order to start, and
is then forgotten. `kickstart` reports success all the same. So the updater waits
for that to be over before it starts the daemon, for a minute at most. If it takes
longer, or the updater is killed, the staging directory stays with its mark and the
next run starts the daemon. A rollback that cannot start it leaves such a directory
too.

**What a rollback keeps, and one that is cut short (2026-12-22).** A product
names top-level entries of its data directory in `Product.KeepOnRollback` that
must not go back in time. The copy taken before an update leaves them out, and
a rollback, or the undoing of a failed update, leaves them as they are. The
restored release has to cope with a newer version of them. So a release that
writes one of them in a format the previous release cannot read does not keep it,
but carries the changes over instead. For the credential store a test compares
the format with a file the previous release wrote. For that, and for what a whole
file is too coarse for, `Updater.AfterRestore` changes the older state, with the
newer one to read, before it goes live.
One of them can be a link that the operator made, such as to another disk. The link
stays, for an update and for a rollback. What it leads to is neither copied nor replaced.

**Older state goes live in one step (2026-12-22).** The host starts the service
again after a power failure, whatever the verb was doing. So the older state is
made ready in a directory beside the live one, `AfterRestore` runs there, and
then the two directories change places in one rename. No release, however old,
finds data of two versions, or data the hook has not seen.

Where that is not possible, the entries are renamed one by one: on Windows, for a
data directory that is a file system of its own, and for one with access rules
of its own that a new directory would not have. `update-mixed.json` is in the
data directory while that happens, and each product calls `CheckState` under its instance
lock, before it opens anything there. It refuses to start and names the command that finishes
the update.

A release from before `CheckState` does not know that mark. If the host comes
back during those renames, it starts on what is there: it can fail, or take a
directory with entries missing for a new install. The window is the renames
alone, well under a second, unless the data directory is a file system of its
own, where the entries have to be copied. The next run of the verb still puts
the state right.

**A run after every boot settles what a power failure cut off (2026-12-22).** It
runs `update --settle`, apart from the daily `--scheduled` run: that one may
install a new release, and its timer has a random delay of up to an hour.
`--settle` only finishes an update or a rollback that was under way. It never
uses the network, and leaves quietly when there is nothing to finish or when an
update holds the lock. It exits 0 when the host ends up on one whole release, the
older one included, and 1 when it could not be settled, so that systemd, launchd
and the Windows task show a failure only when someone has to act.

**That run comes again every five minutes (2026-12-26).** If only the updater is ended
and the host keeps running, the service could stay down until the next night. The
same command is run again, and it knows the first run after a boot from a later one:
Linux and macOS give every boot a name, and on Windows it keeps one in a registry key
that a restart removes. A later run with nothing to finish only reads and says nothing.

- **Slower after three tries.** Then it tries once an hour, and the status says when
  (`nextTry`). A service that was stopped since starts the count anew. The nightly run
  always tries. The count is in the updater's private directory, because the service
  account can write the status.
- **The service is not taken from anybody.** An undoing that was put off leaves the
  service running, and the repeated run leaves it alone while a process has the data.
- **Stopped by the updater.** Before the updater stops the service it notes that on the
  disk. Such a note left behind means that it was ended meanwhile. If the service is
  still stopped, not disabled, and nobody has used the data since, the run starts it.
  Anything else is somebody's wish, and the note goes. The note is written anew once the
  service is down, because until then the service itself uses the data. If the updater is
  ended while it waits for that, the service can stay down. A service that an administrator
  stops in the few minutes between the cut and the next run cannot be told apart, unless
  it had been started since.
  To keep a service down, disable it in a way that also stops others from starting it:
  `systemctl mask`, `launchctl disable`, or the start type "disabled" on Windows. No
  run starts such a service. `systemctl disable` only says that it does not start with
  the host, and an updater does not go by it.
- **A restart that Windows has planned.** Windows starts a failed service again after
  the delay in its recovery actions, also when somebody has stopped it meanwhile. An
  upgrade, by the updater or the installer, waits up to 15 seconds for that. For a later
  one it disables the service. A restart that came counts as a new start, after which
  another can be planned, so a delay of more than half the wait ends with a disabled
  service too. Before that it writes the start type to
  `HKLM\SOFTWARE\MustardSeedNetworks\ServiceHeldOff`, and on the disk. Starting the
  service, undoing the upgrade or finishing it puts the start type back, and so does the
  updater before it drops its own note that it had stopped the service. After a cut the
  service stays off, and the product's `status` says that an upgrade has disabled it. If
  the updater was cut off, its next run puts that right. If the installer was, the next
  installer does, run by hand or by the updater for its next update: before that, the
  service may lack its settings. The record counts only while the service is disabled.
  Whoever only looks never drops it. Every run of the updater or the installer first
  drops one whose service somebody has enabled since. If somebody enables the service
  and disables it again before such a run, the record still counts. If somebody only
  turns off the delay of a delayed start before such a run, it comes back, because an
  enabling that was cut off looks the same. An upgrade from a release whose installer
  has the earlier helper was read in the code and not tried. Not covered yet is a
  service that did not run before the upgrade. The installer stops it again at the end,
  and waits up to a minute for a planned restart. A later one starts it after the
  upgrade, when nothing is being replaced any more.
- **The updater and an installer at once.** Nothing keeps somebody from running the
  package while the updater works; only their two calls of Windows Installer wait for
  each other. Each changes the start type and its record under one lock, the mutex
  `Global\MustardSeedNetworks-start-<service>`. One of that name that administrators did
  not make is ignored, and the two are not kept apart then: that is accepted. The record
  says whether an installer disabled the service, and the installer takes over what the
  updater has disabled. The updater does not enable or start such a service while
  Windows Installer is at work, whichever package that installs. It waits up to two
  minutes for the end of that, and otherwise leaves its note for its next run. What it
  has disabled itself it enables at any time, or an unrelated package could keep the
  service down. An installer that begins after the updater's last look, right before the
  service is stopped, still meets it.

- **Another program changes packages.** With dpkg or rpm locked, what was cut short
  cannot be finished. The run looks at the lock (`F_GETLK`) and never takes it: that
  alone could make somebody's `apt install` fail. While the lock is held nothing is
  stopped or changed. Only the release that ran before is started, on its own data. The
  other one may be there without its package's script having run, and nobody could undo
  the update if it does not work, so the service stays stopped then. An administrator
  can start it, and nothing stops it. Both packages must put the program in place before
  the service's unit file and whatever else the service reads as it starts. dpkg 1.22
  and rpm 4.14, 4.16 and 6.0 replace the files in the package's order, measured with
  small packages, so the earlier program never starts with later files. The packages of
  the four products were only read: before the program they have empty folders in `/etc`
  at most. Cut off in the middle was a test package with a program, a unit and one large
  file. A release that this run has seen healthy, and has stopped for its package, is
  started again. Nothing is started once the program on the disk is another file than
  the one this run is made of: whoever holds the lock may be replacing just this
  package. A replacement between that comparison and the start is not noticed. Two
  starts do not look at the lock: that of an update whose record is damaged as well, which
  nothing could undo later either, and that after an undoing which could not begin, if the
  lock was taken since the look. The status, the log and `<product> update` say who holds
  the lock, and that a stopped service stays so until then ([Status.Waiting]). A release
  that somebody has installed since waits for the lock too: its own package may be half
  installed. No try is counted, also if the lock is taken between the look and the
  updater's own command.

  The runs are quiet, and one line an hour names the process that holds the lock. rpm
  waits for its lock itself once it was called, with the service stopped. That can be
  long, for instance while `apt` waits for an answer. A package command that fails counts
  as kept out by the lock whenever the lock is held right after it. If something else was
  wrong, that shows at the first run after the lock is free. An undoing or a rollback
  keeps another copy of the data each time it loses that race, and after four times it is
  left to an administrator, as one that was cut short four times is. A rollback that has
  not begun is refused while the lock is held, with nothing changed.
- **What is saved while the updater waits can be replaced.** After a restart in the middle
  of an update the service starts as always, before the updater has looked, and the data
  can then belong to the release that is being put back. What is saved until the updater
  goes on may end up only in the `replaced-data` folder, which the status names. A service
  that waits for the updater at every boot would be worse. Not measured: a power cut at
  exactly that point, and a restart in the middle of a rollback.
- **A new update looks at that lock first.** It looks before the download and again right
  before it stops the service, and does not begin while the lock is held (outcome
  `packages_busy`). An automatic update comes again the next night. A request stays as it
  is: only writing its file starts the updater, so an untouched one starts nothing. Once
  the lock is free, the repeated run writes it again, without installing anything itself.
  If another program is quicker than the updater then, the request waits once more, so
  there is one try at most each time the lock is given back. The repeated runs are minutes
  apart, so they stay far from the limit at which systemd stops watching for requests
  (five starts in ten seconds, unless the unit says otherwise). The updater removes the
  request only after the second look, so a newer request is never overwritten. After such
  a wait it is also written again if a run by hand was in the way in between.
  What an administrator asked for waits 24 hours at most, counted from when it was asked,
  and is then dropped with the cause `packages_busy`. On macOS, which has no
  such lock, the run never writes one. An update by hand only says why it does not begin. A
  package that is removed takes the request file away, or it would wait for the next
  installation.
  A lock that is taken after the service was stopped still makes the update fail, or wait
  with rpm.
- **Windows Installer is at work.** It has no lock to look at, and only its own calls
  wait for each other: the updater's comes after the service is stopped. So an installer
  of whatever program counts like a held lock for as long as it is at work. A run that
  finds one ends before it touches anything, and starts no service either, since the
  installer may be replacing just that program. An installer that never ends so keeps a
  stopped service down for as long; the status says why. A new update looks at the same
  two places and waits in the same way (`packages_busy`). Writing the request starts
  nothing on Windows, so the repeated run also starts the updater's own task then. With
  updates switched off that task installs nothing. If an installer begins right after
  the second look, Windows Installer turns the updater's away. After five minutes of
  that the request is written back and the service is started again; nothing has
  changed, and the request waits too. No newer request is written over: the service,
  which writes an administrator's, is normally still stopped then, and a scheduled run,
  which can keep an automatic update as a request, ends before that while another run is
  under way. Only if the other installer has started the service itself, a request made
  in the same few milliseconds could be. If the request cannot be written back or the
  service does not start, the update has failed, and the status says to ask again. Not
  covered is an installer that begins after the first look: clearing up, and starting a
  service that an earlier run has left stopped, can then run beside it.
- **The repeated run on Windows.** The task has two triggers: two minutes after a start
  of the computer, and every five minutes without an end. The second is there because a
  task that a package registers anew would otherwise come again only after the next
  start. It also comes during the first two minutes, and then ends at once. After a
  shutdown with fast startup it does not wait. According to
  [Microsoft](https://learn.microsoft.com/en-us/windows/win32/power/system-power-states),
  services are not started again after such a shutdown but go on in the state they were
  in. We conclude that the run does no harm then; that was not tried. Should the service
  manager not answer yet, the run fails and the next one tries. A run that Windows would
  start beside another one of the task is left out.
- **An upgrade by hand that was cut off.** A run finishes the last step of one only if
  the computer has started since. Until then somebody may have set the service
  themselves. The installer notes that in a key which goes with a restart. The run looks
  at each time whether such a step is owed, so one that was ended meanwhile is not the
  last. If only the package was ended, the service stays as it was then until the next
  restart or the next installer: one that was stopped before runs, starts with the
  computer, and Windows does not start it again if it fails. If it was ended while it
  had the service disabled, the product's `status` says to run the installer again. A
  shutdown with fast startup may count as no restart, since the key can survive it. The
  nightly run has no rule of its own for this: it cannot tell what was left from what
  somebody has set since. Not covered is an update by the updater and an upgrade by hand
  that were both cut off. The first run finishes the update, and only a later one sets
  the service as it was before the upgrade. If somebody has started the service in those
  minutes, it is stopped again.

What an earlier run has left over and nothing finishes is reported by the first run after a
boot and by the nightly one, not by the repeated ones. With Windows' fast startup the key
can survive, and then the first full run is the nightly one.

The timer uses `OnUnitInactiveSec=`: `OnActiveSec=` begins again with every
`systemctl daemon-reload`, and every package install does one. The unit sets
`LogLevelMax=notice`, or systemd logs three lines per run, and also
`SyslogLevel=notice`, or the program's own lines are lost with them.

**An older release's folders are not taken over (2026-12-26).** Releases up to
roots 0.76.1 keep their folders beside the data, and no later release looks for
them there. The place is worked out anew on each run from the owners and modes of
the directories above the data.

**Going back is offered only when it can work (2026-12-24).** A rollback point is of
one update. It can restore nothing once another release was installed by hand, or
when it does not hold the packages that the installed release's updater needs,
which happens when a product changes how it is packaged. `LoadRollbackPoint` takes
the running release and offers only that release's own point. The next run of the
update verb withdraws the offer and removes the point with its copy of the data. It
keeps the records of which releases automatic runs skip. It touches nothing while an
update is unfinished, or when the installed release is not known. If the older
release was installed by hand, only the offer goes: the copy is of that release's own
data, and may be the only one it can read. The next update replaces it.

**A folder that nothing needs says so itself (2026-12-24).** An update's folder is
marked disposable before anything goes into it, and that mark becomes the
attempt's in one rename, just before the first change to the product. A run that
is cut off earlier, in the download or in the copy of the data, leaves a folder
that the next run removes, a run that installs nothing included. It does so only
while it holds the updater's own lock, follows no link, and removes the mark last.
The disposable mark alone is not enough: if the version it names is installed, or
the installed version is not known, a power cut may have taken the rename back,
and the folder stays. A folder with neither mark, or with a damaged one, can hold
the only whole copy of the data. It stays, and every run logs where it is.

**A new release that is still starting is waited for (2026-12-23).** Sixty
seconds are enough for a release that only starts, and too few for one that
first changes a large database. A fixed longer limit would only be wrong for
another size, and would leave a broken release up for that long. So the service
says in its instance lock what it is doing, before each step that can take long
(`Lock.SetStarting`), and the work itself says that it gets on (`Lock.Advance`).
The updater waits while it does, for up to 30 minutes in all. Sixty seconds
without progress are a failure, and so is a service that was started again
meanwhile. A run that settles a cut-off update does not start such a release a
second time. A host that limits the update job itself has to allow twice the 30
minutes, because the release an undone update goes back to is waited for too.

**A failed rollback keeps what changed on the older release (2026-12-22).** The
older release is up while its health is checked, and an operator may revoke
access on it. When it fails and the newer release goes back, `BeforeForward`
carries such a change into the newer state before that goes live. An error there
does not hold the newer release back. `update-live.json` goes live with a state
and says which one it is, so that a run after a cut knows whether the older
state can still be read, and does not replace a newer state that has been in use
since.

A rollback can lose power after any change it makes. It first copies the state
it replaces, whole, into the rollback directory, and the state it restores is
copied back, not moved, so both stay whole until the end. The next run, whatever
it was asked for, starts the restore over before anything else. It must not pick
up where the last one stopped: the host may have started the newer release
meanwhile, on data that was half back. A rollback that failed and is
putting the running release back is marked, so a second run continues in that
direction.

**A stopped service (2026-12-24).** An update starts the service, also one that an
operator had stopped: nothing else shows that the new release runs, and the packages
start it anyway. If the update is undone, or stops before it has changed anything, the
service ends up stopped, as it was. The same goes for a rollback. One that has failed
does not count as stopped. An automatic run that nobody asked for leaves a stopped or
disabled service alone, installs nothing, and says so in the log only; finishing an
update that was cut off is no such run. A service that is disabled, or masked under systemd, cannot
be started, so nothing is downloaded or replaced, and the message says how to enable it. Before
an update stops the service, it records in its folder that it is about to, so that the
next run starts what a cut-off one had stopped, and only then removes the folder.

**An update that is cut short (2026-12-22).** After the service has stopped and
its state is copied, and before the new release goes on, the verb marks the
attempt in its staging directory, which holds both verified releases. The next
run settles a marked attempt first, whatever the mode is and without the
network:

- The new release, if it is installed and comes up, is kept.
- The old release, if it is still installed and comes up on state no undoing had
  begun to replace, is kept with everything it saved since.
- Anything else is undone from the start, state and release.

A release that is kept has its package installed again, because the package
manager may have been cut off too: `dpkg` can have a running release on record
as half installed. `update-status.json` says `unsettled` from the mark to the
outcome, so the daemon can tell an operator what to run (`Status.CutShort`). A
new release whose program cannot run at all cannot settle anything; the steps by
hand are in [update-recovery.md](../update-recovery.md).

A host only recovers when the verb runs, so each product's trigger also fires
once after a boot.

**When the kept package cannot be used (2026-12-27).** It can be gone, or no longer
verify. Then an update that was cut off could never be settled, and it blocked every
later one. So the package manager is asked whether it had finished (`Whole`). If it says
so, and the installed program answers with that version, there is nothing to repair.
Only the package step is left out. The service is stopped and started, the data are
handled and every mark is written as if the package had gone on, and the release has to
come up. The outcome says that the installation was checked and not repaired, and why.
It is asked again right before the place of the package step.

The package can also be in order and the package manager refuse it, and the other one as
well, before it changes anything. Then the same is asked. If the release that the package
is for is there and whole, it runs on, and the outcome names the refusal. Otherwise the
service would stay down with a complete release in place.

Only some methods can tell this, or find the service's log, or know what else the system
has on record. The updater asks the system's own method for all of that, also if a product
has put one of its own around it (`CLI.Extend`). A test fails for a question that goes to
the product's.

| Installed as | Counts as whole | Differences that do not count |
|---|---|---|
| deb | `install ok installed` (or `hold`) and the version; `dpkg --verify` names nothing | configuration files; documents that were left out |
| rpm | one entry, of the version; `rpm -V` names nothing | configuration files; the capabilities of the program (`P`), which the package's script sets; the mode (`M`) of `/var/lib/<unit>` and `/var/log/<unit>`, which systemd sets |
| macOS | the receipt is of the version, and each file has its size and checksum | none |
| Windows Installer | one entry, of the version, and its program is installed on this computer; nothing is being installed or undone | the files are not compared: no question for that leaves them unchanged |

Windows Installer takes the old entry away at the start and writes the new one as its last
step before it ends, when the files are there and the service has been started. Seen on
Windows with the published packages of Seed and Trellis. Cut off before that there is no
entry; cut off right after it, four times of four, the program and the service were whole,
and five minutes later too. Its own marks of an installation under way (`InProgress`, the
rollback scripts) were gone after the cut, or never there, so they are not asked. Nor are
the product's tasks, the certificate's trust and the firewall rule (`Parts`): the package
sets them before it writes the entry.

A product's own method can put a second package on after the program's. If the step is left
out, that part is still done (`OwnPart`), because the second package has its own file and
its own record, and can be in order when the first is not. What it cannot bring along is
named in the outcome. It never makes the program count as not whole, and a method around
the system's without that part is named as well. So an undoing no longer fails either if
only the second package does not go on after the program's: that is named instead.

macOS writes the receipt after the package's script has ended, so an installation that
was cut off has the old one or none. rpm has both releases on record until the new one's
script and the removal of the old one are done. What it runs after that (`%posttrans`)
leaves no trace. Seed and Trellis enable their units there, so a unit that is new in that
release can stay off until the next update. The service itself is always started. A
command that fails, was cut off or says something unknown never counts as whole, and
while another program changes packages nothing is asked. A Windows installation from the
`.zip` has no record, so there it stays open.

An administrator can also install a release by hand while an update is open. If its undoing
had put the data back and what it replaced was the same, file by file, the next run says
that the update did not finish, which release runs, and that the update did not change the data.
Both copies are read in full for that, which takes as long as making one of them. The
status names the release that runs and no failure, and nothing is set aside. If the two
differ, or cannot be compared, the replaced data are kept and named as before.

If the installation is not whole, or the data are of two versions, the attempt stays open
and the status says which release to install by hand. Nothing is downloaded: settling
works without the network. Installing the release from before the update is enough,
because its data copy is put back without its package then, and that copy stays until the
release has come up on it. A new rollback asks for both packages before it changes
anything. One that was cut off goes on with that of the release it goes to alone. If the
other one is gone, it goes on, and says that the newer release cannot be put back.

**The daemon never installs.** Every product's unit runs unprivileged
(`NoNewPrivileges`, `ProtectSystem=strict`), so installing stays a privileged
verb run by a root-owned timer, as in stem. The daemon does two unprivileged
things: it looks up the newest tag while checking is on, and, for the Install
button, writes `update-request.json`. A root-owned trigger that watches that
file (a systemd `.path` unit, a launchd `WatchPaths` job) runs the verb, which
takes the request with `Due`. The request chooses no version or source: the verb
resolves the newest release from the saved source and verifies it exactly as a
scheduled run does, and only a newer release is installed. A request left after
checking was turned off is dropped, so turning checking off really stops the
calls.

**An automatic install that a run blocks waits as a request too**, so it does
not wait a day for the timer. Its `trigger` is `automatic`, an administrator's
is `request`. The kept one may do only what the scheduled run it stands in for
may do: the hold applies, and it is dropped unless the mode is still
`automatic` when it is taken. It is written only for a newer release that is
not held, and `version` names that release for the UI; with nothing to install
the status is `up_to_date` or `held` and nothing waits. `SaveRequest` refuses a
request without a trigger. An install file without one, from an earlier
version, is read as `automatic`: at worst an administrator asks again. A daemon
that raises a waiting request again saves the request it read, trigger
included.

The verb records each attempt in `update-status.json` (`StatusFor`), so the UI
can say that the last update rolled back, or found a run active.

All three files are written by the service account and read by root, so each
read stays inside the data directory (`os.OpenRoot`), is capped at 4 KiB and is
strict JSON. The account gains nothing by writing them: it can ask for an
install, never choose what is installed.

**The updater's files have a format (2026-12-26).** After an update is undone or taken
back, the earlier release's updater meets what the later one's wrote, and has to finish
what that one began. So these files only gain fields. Format 1 is what 0.80.0 writes,
and has no number: a file without one is of format 1, and a field that is not known is
refused in it. A later format carries `format`, and `readable_from: 1` for as long as a
release of format 1 can work with it (`pkg/fileformat`). That release then ignores the
fields it does not know, and does not write them again. A test holds every file of
format 1 to the letter, so a new field needs format 2. A file of a later format that
has lost its number is taken for format 1, and then refused only if it has a field that
this release does not know.

A file that cannot be read is never written over. A damaged `hold.json` holds every
release back from automatic runs until somebody asks for an update. A record of an
update that was undone, or `update.json` when it is saved again, stays beside the new
one with `.unread-` and the time in its name. Not kept are a request, which is answered
with the reason, and what the next run writes anew: the last outcome, the service's log
for the page, and when a repeated run may try again. The marks that a release has not
answered yet count by being there, whatever is in them. `update-live.json` and the
record beside the Windows program need no number: unknown fields in them are ignored.

**rpm is not asked for a signature of its own (2026-12-27).** Our `.rpm` files have
none, and a system decides with `_pkgverify_level` whether rpm asks for one (`all`) or
only for the checksums (`digest`). The updater has checked the release's own signature
on that very file, of a kept package too, in the same run. The check is not repeated
right before rpm reads the file: stopping the service and copying the data come in
between. The file is in a folder that only root can change, and root needs no package to
change the system. So the two commands that install one, for an update and for going
back, pass `--define "_pkgverify_level digest"`. rpm still checks the checksums. The
system's setting is not touched, and a package that the updater has not verified never
gets this far.

**macOS installs the signed `.pkg`.** Stem replaced only the binary from the
tarball. Seed's package also carries a Wi-Fi helper app and launchd plists, and
every product's package scripts already stop the daemon before the payload and
bootstrap it after, so the install runs `installer -pkg` with the verified
package. Rollback installs the previous verified package; component packages
carry no downgrade guard.

**Automatic install needs checking.** `Settings.Validate` refuses
`automatic` without `check` on every write and read, so the one switch that
decides whether anything calls out is `check`. Debian installs run dpkg with
`DEBIAN_FRONTEND=noninteractive`, so an unattended update never waits on a
package question.

**Windows installs the release's MSI** when the MSI owns the running binary:
its upgrade code is installed and the binary is in its folder under Program
Files (`Product.WindowsPackage`). The service, the scheduled task, the data
directory's ACL and every shipped file then move with the executable, as they
do on the package platforms. The verb runs from the installed executable, so it
is moved aside first; Windows Installer could otherwise only replace it at the
next restart. The operator's firewall choice is read from the installed
package and passed on, and the certificate trust is left as it is. An MSI
refuses to go back a version, so a rollback first removes the installed one the
way an upgrade does, which keeps trust, task and data. If a run of the same
package was cut off, Windows Installer only undoes that one and answers 1604, so
the verb then looks again at what is installed, and installs.

From the move until the new package is on, there is no program under the
product's name: no service starts, and neither does the task that finishes an
update after a cut. So the verb first writes a record beside the program, in
Program Files where only administrators write. It says which version was moved
aside and whether the package had opened the firewall, which Windows no longer
knows once the package is gone. If the record is there, the package's two
scheduled tasks start the program that was moved aside. When the installed one
is missing, does not run or reports no version, that program copies itself back
and hands over; otherwise it only hands over. It changes nothing if no update is
unfinished, so it never undoes an install by hand or an uninstall, and nothing
if its own version is not the recorded one. The event log then says what to do.
The record goes when the update or the rollback is over.

Windows Installer undoes a removal that was cut off, so the release that was
being removed is on record again beside the one that runs, and Settings > Apps
lists both. At the end of every run without an unfinished update, the verb
removes the other entry the way an upgrade does. The installed release has to be
on record, healthy, and its package at hand and verified; that package is kept in
the verb's own folder while there are two entries, and never more than one. If
the program, the service, a task, the firewall rule, the certificate's trust or
the entry of the installed release is gone afterwards, its package goes on again.
What was there, and the service's environment, is written down before the removal
and forgotten once all of it is there again, so a run after a cut still knows
what to repair. That run first has Windows Installer undo what was cut off, or the
entry would come back later. A failure is only logged, and the next run tries
again. After three tries it says once what is missing and leaves it.

This is proven by ending the update's processes, which is not a power cut: what
Windows had not yet written to the disk survives the one and not the other. The
record and the program that is put back are flushed before the step that relies
on them; what Windows Installer writes is up to Windows Installer.

An install from the zip (arm64, or by hand) takes every file the zip ships. It has
no such record: there the program is missing only between two renames. A cut at that moment
still leaves it missing, and installing the newest release by hand mends it.

On Windows a service refuses to start on data that somebody else could have changed. The
verb looks before it stops the service. So does the installer's helper, for an install by
hand: it ends the install while the service still runs. An uninstall and the way back of a
failed install never run that step. The helper first repairs what `setup reset` repairs,
through the same function (`servicefiles.Layout.Restore`): the service's folders themselves,
the backups, the certificate folder, the certificate and its key. It repairs nothing else,
since a program without raised rights could have written any other file. A repair that fails
ends the install too, and one that succeeded stays if the install ends for another reason.
Then the helper only looks, as the verb does, so a refusal leaves everything else as it was.
The verb passes `UPDATER=1` on every line of msiexec, and the package leaves the step out
then: the verb has already looked, and the service is stopped. The verb repairs nothing: it
is told the folders to check, and not which one of them holds the certificate. The helper
knows the folders of a service without settings of its own: a certificate folder that the
service's environment names is neither repaired nor checked.

An installer that starts a service has to know whether it came up. It knows neither the data
folder nor the port, so a Windows service says it in the registry: which process it is, the
step it is at with a number that grows, and that it serves. `winservice.Run`, `instance.Lock`
and `httpserver.Start` write that, so a product needs no code for it. Only administrators can
write the values, and they are gone when the computer starts again. A service that cannot
write them runs all the same and logs that once.

One more value stays on the disk: that the data are about to change in a way that the release
before may not be able to use. The product sets it with `instance.Lock.DataChanges`, after the
copy and before the first change. If that fails, the data stay as they are. Putting the older
release back is right only without that value.

The package does not let Windows Installer start the service. The helper does (`StartAndFollow`)
and waits as the verb does: up to 60 seconds without a sign, and 30 minutes in all. A start
that Windows makes after a failure is another process and no success. `CheckStarted` looks once
more before the upgrade is final. If the service does not come up, the package undoes the
upgrade, and `StopStarted` first stops the service, which Windows would do only for a start of
its own. With the value above the new release stays instead: the reason goes to the event log,
and `ReportStart` ends the installer with an error once nothing can be undone. A first install
is always undone, since there is no older release to protect and its data stay. A service that
was stopped or disabled is not started, so nobody has tried the new release then. For a run of
the verb the package leaves these steps out: the verb starts the service and decides.

If the computer stops during the wait, or somebody cancels, Windows undoes the upgrade whatever
the service has done. The helper then says in the event log that the older release may not be
able to use the data, and that running the new installer again repairs it.

## Consequences

- Stem keeps its own copy until it adopts this package (msn-plans STM-24), and
  gains the notice and the separate check opt-in when it does.
- The Install button waits for whatever starts the verb (`Starter`). Before a
  product saves a request it asks whether the systemd path unit, the launchd job
  or the scheduled task is there, and refuses if it is missing, switched off or
  failed: such a request would wait without a word, and run by surprise later.
  A system that gives no usable answer does not block the request. On Windows no
  file watch exists, so the daemon also starts the task itself, and withdraws
  the request if that fails.
  `Requests` does this for every product: asking, raising an install when a run
  ends, dropping an expired rollback, and saying why the updater is down. The
  product keeps its HTTP answers, their wording and when it may ask.
- The state copy covers the data directory only. Configuration a product
  keeps elsewhere (seed's `/etc/seed`) is not rolled back with it; a release
  that changes that layout has to migrate it forward-compatibly.
- The update verb still refuses while the product's run lock is held. A product
  that is usually running something (NIAC's simulation) tells the operator in
  its notice rather than updating under it.
