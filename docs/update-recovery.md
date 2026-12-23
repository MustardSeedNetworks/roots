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
verified, in a hidden directory named `.<product>-update-` and some letters,
beside the data directory. Put it back by hand, then let it settle the rest.

Do not remove that directory, and do not uninstall the product the ordinary way
first: it holds the only whole copy of your data from before the update.

`<version>` below is the release you had. It is the name of one of the two
directories in there; the other is the release that does not run. `<product>` is
the product's command: `seed`, `stem`, `niac` or `trellisd`.

**Debian and Ubuntu**

```sh
old=$(sudo find /var/lib -maxdepth 4 -path '*/.<product>-update-*/<version>/*.deb')
sudo dpkg -i "$old"
sudo <product> update
```

**Fedora and RHEL**

```sh
old=$(sudo find /var/lib -maxdepth 4 -path '*/.<product>-update-*/<version>/*.rpm')
sudo rpm -U --oldpackage --replacepkgs "$old"
sudo <product> update
```

**macOS**

```sh
old=$(sudo find /usr/local ~/Library/Application\ Support -maxdepth 4 -path '*/.<product>-update-*/<version>/*.pkg')
sudo installer -target / -pkg "$old"
sudo <product> update
```

**Windows**, in an elevated PowerShell. An MSI does not replace a newer one, so
the new release comes off first. `UPGRADINGPRODUCTCODE` makes that the kind of
removal an upgrade does, which leaves your data alone. Do not leave it out.

```powershell
$name = '<Product name in Settings > Apps>'
$code = (Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*' |
  Where-Object DisplayName -eq $name).PSChildName
$old = Get-ChildItem -Force "$env:ProgramData\.<product>-update-*\<version>\*.msi",
  "$env:ProgramData\*\.<product>-update-*\<version>\*.msi"
Start-Process -Wait msiexec "/x $code /qn /norestart UPGRADINGPRODUCTCODE=$code"
Start-Process -Wait msiexec "/i `"$($old.FullName)`" /qn /norestart FIREWALL=0 TRUSTCERT=0 OPENSETUP=0"
& "$env:ProgramFiles\<Product>\<product>.exe" update
```

If the web interface was open to the network, use `FIREWALL=1`.

CI runs the Linux and macOS steps as they are written here, against real packages
(`scripts/test-update-kill.sh` and `scripts/test-update-recovery-macos.sh`).
`pkg/update/updatetest` runs the Windows ones against each product's own MSI.
