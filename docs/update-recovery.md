# When an update was cut off

An update that loses power, or whose host crashes, is settled by the next run
of `<product> update`: from a timer, within minutes, or by hand. It needs no network and runs
whatever the update mode is. A release that comes up is kept. Anything else is
undone, state included. Until then the product's log says
`event=update.unsettled`, and its Updates page says the update is not finished.

```sh
sudo <product> update
```

On Windows, run `<product> update` in PowerShell or a Command Prompt as
administrator.

If the service refuses to start and says that an update was cut off while it was
replacing the data, that is the same case. Run the command, then start the
service.

## If that command cannot run

The new release's program may not run at all, and then it cannot settle
anything. The package of the release you had is still on the host, already
verified, in a hidden directory named `.<product>-update-` and some letters,
which only root can open. Put it back by hand, then let it settle the rest.

That directory is in the nearest one above the data directory that only root can
change: `/var/lib` for the Linux packages. On macOS it is `/usr/local` or the
product's own directory in there, `/var/db` where other accounts can write to
`/usr/local`, or `/Users` for data in your home. Releases built with roots
v0.76.1 or earlier keep it beside the data directory instead. The steps below
look in all of these places.

The first run of a later version moves such an older directory. After that it is
moved only when a rollback, or an update that was undone, went back to the
version that made it. If the log says `event=update.old_folder_ignored` and the
directory is one you know, move it to the place the log names and run the update
again.

Do not remove that directory, and do not uninstall the product the ordinary way
first: it holds the only whole copy of your data from before the update.

`<version>` below is the release you had. It is the name of one of the two
directories in there; the other is the release that does not run. `<product>` is
the product's command: `seed`, `stem`, `niac` or `trellisd`.

**Look for `attempt.json` in that directory first.** The steps assume that the
release you put back can finish a cut-off update, and that it refuses to start
on data that is half replaced. Releases built with roots v0.76.0 or later do
both, and leave that file. After the package is in, such a release may start on
data the new one changed. If it runs on them, `update` leaves them as they are,
and keeps the copy from before the update: see "The data from before the update"
below.

If there is no `attempt.json`, the release you had is older. Its `update` cannot
finish this, and would look for a newer release instead. Leave out `update` and
the `&&` before it, and stop the service as soon as the package is in. Your data
from before the update is in `state` in that directory.

Each block stops at the first step that fails, and installs nothing unless it
finds exactly one package. If it stops, do not go on with the rest: look at the
hidden directories first.

**Debian and Ubuntu**

```sh
old=$(sudo find /var/lib -maxdepth 4 \
  -path '*/.<product>-update-*/<version>/*.deb' -user root -type f)
sudo test -f "$old" &&
  sudo dpkg -i "$old" &&
  sudo <product> update
```

**Fedora and RHEL**

```sh
old=$(sudo find /var/lib -maxdepth 4 \
  -path '*/.<product>-update-*/<version>/*.rpm' -user root -type f)
sudo test -f "$old" &&
  sudo rpm -U --oldpackage --replacepkgs "$old" &&
  sudo <product> update
```

**macOS**, as the user who runs the product: `~` must be your own home. In a root
shell (`sudo -i`) it is root's.

```sh
old=$(sudo find /usr/local ~/Library/Application\ Support \
  $(sudo find /Users /var/db -maxdepth 1 -name '.<product>-update-*') -maxdepth 4 \
  -path '*/.<product>-update-*/<version>/*.pkg' -user root -type f)
sudo test -f "$old" &&
  sudo installer -target / -pkg "$old" &&
  sudo <product> update
```

**Windows**, in PowerShell as administrator. An MSI does not replace a newer one, so
the new release comes off first. `UPGRADINGPRODUCTCODE` makes that the kind of
removal an upgrade does, which leaves your data alone. Do not leave it out.

```powershell
$name = '<Product name in Settings > Apps>'
$code = (Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*' |
  Where-Object DisplayName -eq $name).PSChildName
$old = Get-ChildItem -Force "$env:ProgramData\.<product>-update-*\<version>\*.msi",
  "$env:ProgramData\*\.<product>-update-*\<version>\*.msi"
if (@($old).Count -ne 1 -or @($code).Count -ne 1) {
  "Stopped: found $(@($old).Count) packages and $(@($code).Count) installed products, not one of each."
} else {
  $off = Start-Process -Wait -PassThru msiexec "/x $code /qn /norestart UPGRADINGPRODUCTCODE=$code"
  if ($off.ExitCode -notin 0, 3010) { "Stopped: the removal failed with $($off.ExitCode)." } else {
    $on = Start-Process -Wait -PassThru msiexec "/i `"$($old.FullName)`" /qn /norestart FIREWALL=0 TRUSTCERT=0 OPENSETUP=0"
    if ($on.ExitCode -notin 0, 3010) { "Stopped: the installation failed with $($on.ExitCode)." } else {
      & "$env:ProgramFiles\<Product>\<product>.exe" update
    }
  }
}
```

**Windows without PowerShell**, in an elevated Command Prompt. These are the same
steps, but here you compare what each one prints, and stop yourself if it is not
what is described. First find the package and the installed product:

```bat
dir /s /b /a-d "%ProgramData%\<product>-<version>-windows-*.msi" | findstr /l /i ".<product>-update-"
reg query HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall /s /d /e /f "<Product name in Settings > Apps>"
```

The first has to print one path, the `<package>` below. The second has to print
one key, whose last part, with its braces, is the `<code>` below. If either
prints none or more than one, stop. Then take the new release off, without
leaving out `UPGRADINGPRODUCTCODE`:

```bat
start /wait "" msiexec /x <code> /qn /norestart UPGRADINGPRODUCTCODE=<code>
echo %errorlevel%
```

Go on only if that prints 0 or 3010. Put the old release on:

```bat
start /wait "" msiexec /i "<package>" /qn /norestart FIREWALL=0 TRUSTCERT=0 OPENSETUP=0
echo %errorlevel%
```

Again, go on only after 0 or 3010:

```bat
"%ProgramFiles%\<Product>\<product>.exe" update
```

For both ways: if the web interface was open to the network, use `FIREWALL=1`.

The last command also gives the service back the environment you set on it,
which putting a package on by hand drops. The update saved it, readable only by
administrators, until it is settled. If you set any environment on the service
in the meantime, that whole set is kept and the saved one is dropped, so set
every variable the service needs. If you cleared it, the saved one comes back.
The log says which one the service has (`event=update.service_environment`), or
that the saved one could not be read (`event=update.service_environment_lost`):
then set it again.

### The data from before the update

`update` cannot know which data you want: those the new release may have changed,
or those from before the update. So it changes nothing. The release you had runs
on the data as they are, with everything that was saved since. The copy from
before the update is moved to `.<product>-update-replaced-data/before`, in the
same place as the hidden directory above. The message names it, and the release
that may have changed the data last. Only one such directory is kept: the next
update that is undone, or removing the product with its data, takes it away.

If the release you had does not run on the data, `update` puts the copy back
itself, and keeps the data it replaced.

If something is wrong with the data, go back to the copy. What was saved since
the update is then no longer live:

1. Stop the service.
2. Move everything out of the data directory to a folder that only
   administrators can read. Do not delete it.
3. Copy what is in `before` into the data directory, with its owners and access
   rights: `sudo cp -a` on Linux, `sudo cp -Rp` on macOS, and on Windows
   `robocopy <before> <data directory> /E /COPYALL` in an elevated Command Prompt.
   Do not start the service yet.
4. Move back what `before` leaves out on purpose, such as accounts, licenses,
   approvals of network adapters and logs. That is every file and directory,
   hidden ones too, that is directly in the folder of step 2 and not in `before`,
   except names that end in `-wal` or `-shm`: they belong to the newer database.
   Move back `update.json` and all names that begin with `update-` as well, in
   place of those from `before`: the updater goes by them.
5. Start the service, and check who may sign in. A password that was changed since
   the update can be the old one again, and an account or an API token that was
   removed since can be back.

CI puts the release back with the Linux and macOS steps as they are written here,
against real packages
(`scripts/test-update-kill.sh` and `scripts/test-update-recovery-macos.sh`), with a
new release that has run and changed the data. `pkg/update/updatetest` runs the
Windows removal and installation against each product's own MSI, without looking
for the package or settling.

## If that command runs and fails

If the message names a process, the product was started by hand and still works with the
data. Stop that process and run the command again.

If the data could not be replaced, for example because the disk is full, the service
is started again with the release and the data that are there. Otherwise it stays
stopped. The copy of your data that the message names is whole, so nothing is lost, and running the command again does no harm. A newer
release can carry the fix. Install its package over the one you have, which
does not touch the data, and run the command again. It puts your data back if
that is needed, keeps the release you have just installed, and says so.

```sh
sudo dpkg -i <newer package>.deb      # Debian and Ubuntu
sudo rpm -U <newer package>.rpm       # Fedora and RHEL
sudo <product> update
```
