# When an update was cut off

An update that loses power, or whose host crashes, is settled by the next run
of `<product> update`: from the timer, or by hand. It needs no network and runs
whatever the update mode is. A release that comes up is kept. Anything else is
undone, state included. Until then the product's log says
`event=update.unsettled`, and its Updates page says the update is not finished.

```sh
sudo <product> update
```

On Windows, run `<product> update` in an elevated PowerShell.

If the service refuses to start and says that an update was cut off while it was
replacing the data, that is the same case. Run the command, then start the
service.

## If that command cannot run

The new release's program may not run at all, and then it cannot settle
anything. The package of the release you had is still on the host, already
verified, in a hidden directory beside the data directory. Put it back by hand,
then let it settle the rest.

Do not remove that directory, and do not uninstall the product the ordinary way
first: it holds the only whole copy of your data from before the update.

`<version>` below is the release you had. It is the name of one of the two
directories in there; the other is the release that does not run.

**Debian and Ubuntu**

```sh
sudo dpkg -i /var/lib/.<product>-update-*/<version>/*.deb
sudo <product> update
```

**Fedora and RHEL**

```sh
sudo rpm -U --oldpackage --replacepkgs /var/lib/.<product>-update-*/<version>/*.rpm
sudo <product> update
```

**macOS** (`/usr/local/<product>` is the data directory)

```sh
sudo installer -target / -pkg /usr/local/.<product>-update-*/<version>/*.pkg
sudo <product> update
```

**Windows**, in an elevated PowerShell. An MSI does not replace a newer one, so
the new release comes off first. `UPGRADINGPRODUCTCODE` makes that the kind of
removal an upgrade does, which leaves your data alone. Do not leave it out.

```powershell
$name = '<Product name in Settings > Apps>'
$code = (Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*' |
  Where-Object DisplayName -eq $name).PSChildName
$old = Get-ChildItem -Force "$env:ProgramData\.<product>-update-*\<version>\*.msi"
Start-Process -Wait msiexec "/x $code /qn /norestart UPGRADINGPRODUCTCODE=$code"
Start-Process -Wait msiexec "/i `"$($old.FullName)`" /qn /norestart FIREWALL=0 TRUSTCERT=0 OPENSETUP=0"
& "$env:ProgramFiles\<Product>\<product>.exe" update
```

If the web interface was open to the network, use `FIREWALL=1`.

The last command also gives the service back the environment you set on it,
which putting a package on by hand drops. The update saved it, readable only by
administrators, until it is settled. If you set any environment on the service
in the meantime, that whole set is kept and the saved one is dropped, so set
every variable the service needs. If you cleared it, the saved one comes back.
The log says which one the service has (`event=update.service_environment`), or
that the saved one could not be read (`event=update.service_environment_lost`):
then set it again.

## If that command runs and fails

The service stays stopped. The copy of your data that the message names is
whole, so nothing is lost, and running the command again does no harm. A newer
release can carry the fix. Install its package over the one you have, which
does not touch the data, and run the command again. It starts over from the
copy, and puts back the release that the copy belongs to. So once the service
runs, update again.

```sh
sudo dpkg -i <newer package>.deb      # Debian and Ubuntu
sudo rpm -U <newer package>.rpm       # Fedora and RHEL
sudo <product> update
```

`scripts/test-update-kill.sh` runs the Linux steps against real packages, and
`pkg/update/updatetest` the Windows ones against each product's own MSI. The
macOS steps are not tested.
