#!/usr/bin/env bash
# Update a real macOS package to a release whose program cannot run, cut the
# updater off before it can undo that, and put the Mac right by hand with the
# steps in docs/update-recovery.md. Do it for both places the products keep
# their data: the install directory (stem) and a directory in it (seed, niac).
# Then end only the updater, and see the repeated job bring the service back.
#
# It installs a package and a launchd service, so run it on a throwaway Mac: a
# GitHub runner. It needs Go, and sudo without a password.
set -euo pipefail
cd "$(dirname "$0")/.."

[[ $(uname) == Darwin ]] || { echo "this runs on macOS only" >&2 && exit 2; }
[[ ${CI:-} == true ]] || { echo "this installs a package and a service; set CI=true on a Mac you can throw away" >&2 && exit 2; }

install_dir=/usr/local/widget
settle_plist=/Library/LaunchDaemons/com.widget.settle.plist
arch=$(go env GOARCH)
work=$(mktemp -d)
clean_host() {
	sudo launchctl bootout system/com.widget.settle 2>/dev/null || true
	sudo launchctl bootout system/com.widget 2>/dev/null || true
	sudo rm -rf "$install_dir" /usr/local/.widget-* /var/db/.widget-* /usr/local/bin/widget \
		/Library/LaunchDaemons/com.widget.plist "$settle_plist" /opt/releases /var/log/widget-served /var/db/widget-certs
	sudo pkgutil --forget com.widget.pkg >/dev/null 2>&1 || true
}
trap 'clean_host; rm -rf "$work"' EXIT

fail() {
	echo "FAIL (data in $data): $*" >&2
	cat "$work"/*.log >&2 || true
	sudo launchctl print system/com.widget >&2 || true
	sudo find /usr/local -maxdepth 4 -path '*/.widget-*' >&2 || true
	sudo find /var/db -maxdepth 1 -name '.widget-*' >&2 || true
	exit 1
}

# build_package VERSION makes a package as the products do: its scripts stop the
# service before the payload goes down, and bootstrap it after.
build_package() {
	local version=$1 root=$work/root scripts=$work/scripts out=$work/releases/v$1
	rm -rf "$root" "$scripts" && mkdir -p "$root$install_dir/launchd" "$scripts" "$out"
	if [[ $version == 4.0.0 ]]; then
		# It changes the data as a service, in a way that 1.0.0 does not notice. As an
		# updater it is no use.
		cat >"$root$install_dir/widget" <<BROKEN
#!/bin/sh
[ "\$1" != serve ] || echo 4 >"$data/part1/note"
exit 1
BROKEN
	else
		CGO_ENABLED=0 go build -buildvcs=false -ldflags "-X main.version=$version -X main.dataDir=$data -X main.certDir=/var/db/widget-certs" \
			-o "$root$install_dir/widget" ./pkg/update/testdata/killtest
	fi
	chmod 755 "$root$install_dir/widget"
	cat >"$root$install_dir/launchd/com.widget.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>com.widget</string>
	<key>ProgramArguments</key><array><string>/usr/local/widget/widget</string><string>serve</string></array>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
	<key>ThrottleInterval</key><integer>5</integer>
</dict>
</plist>
PLIST
	cat >"$scripts/preinstall" <<'SCRIPT'
#!/bin/bash
launchctl bootout system/com.widget 2>/dev/null || true
sleep 1
exit 0
SCRIPT
	cat >"$scripts/postinstall" <<'SCRIPT'
#!/bin/bash
set -e
plist=/Library/LaunchDaemons/com.widget.plist
chown -R root:wheel /usr/local/widget
mkdir -p /usr/local/bin
ln -sf /usr/local/widget/widget /usr/local/bin/widget
launchctl bootout system/com.widget 2>/dev/null || true
cp /usr/local/widget/launchd/com.widget.plist "$plist"
chmod 644 "$plist"
launchctl bootstrap system "$plist" || echo "could not bootstrap the service"
exit 0
SCRIPT
	chmod 755 "$scripts"/*
	COPYFILE_DISABLE=1 pkgbuild --quiet --root "$root" --identifier com.widget.pkg --version "$version" \
		--scripts "$scripts" --install-location / "$work/component.pkg"
	productbuild --quiet --package "$work/component.pkg" "$out/widget-$version-darwin-$arch.pkg"
}

as_root() { sudo "$@"; }
serving() {
	for _ in $(seq 60); do
		sudo curl -fsS -m 5 --cacert /var/db/widget-certs/server.crt https://localhost:9123/ 2>"$work/curl.log" && return 0
		sleep 0.5
	done
	return 1
}
receipt() { pkgutil --pkg-info com.widget.pkg | sed -n 's/^version: //p'; }
latest() { echo "$1" | sudo tee /opt/releases/latest >/dev/null; }

for data in "$install_dir" "$install_dir/data"; do
	clean_host
	rm -rf "$work/releases"
	build_package 1.0.0
	build_package 4.0.0
	sudo mkdir -p /opt && sudo cp -R "$work/releases" /opt/releases

	# 1.0.0, on its own state.
	sudo bash -c 'for i in $(seq 40); do mkdir -p "$0/part$i"; echo 1 >"$0/part$i/schema"; echo loose >"$0/part$i/access"; done; echo 1 >"$0/part1/note"' "$data"
	as_root installer -target / -pkg "/opt/releases/v1.0.0/widget-1.0.0-darwin-$arch.pkg" >"$work/install.log" 2>&1 || fail "1.0.0 was not installed"
	[[ $(serving) == 1.0.0 ]] || fail "1.0.0 did not come up"

	# The update puts 4.0.0 on, and is cut off while it waits for it to come up.
	latest v4.0.0
	as_root /usr/local/bin/widget update >"$work/update.log" 2>&1 &
	for _ in $(seq 600); do
		[[ $(receipt) != 4.0.0 ]] || pgrep -x installer >/dev/null || break
		sleep 0.1
	done
	[[ $(receipt) == 4.0.0 ]] || fail "4.0.0 was not installed"
	sudo pkill -KILL -xf '/usr/local/bin/widget update' || fail "the update ended before it was cut off"
	wait || true
	grep -q 'part1/note' "$install_dir/widget" || fail "the update was cut off too late: 4.0.0 is gone again"
	[[ $(sudo cat "$data/part1/note") == 4 ]] || fail "4.0.0 did not change the data"
	latest v1.0.0
	as_root widget update >"$work/broken.log" 2>&1 && fail "the program that cannot run settled the update"

	# An operator's shell: zsh, not as root.
	steps=$(./scripts/recovery-steps.sh macOS widget 1.0.0)
	echo "$steps"
	# A second package that root owns stops them; one that anybody else left does not.
	planted=/usr/local/.widget-update-planted
	sudo mkdir -p "$planted/1.0.0"
	echo 'not a package' | sudo tee "$planted/1.0.0/planted.pkg" >/dev/null
	zsh -ec "$steps" >"$work/two.log" 2>&1 && fail "the steps went on with two packages"
	[[ $(receipt) == 4.0.0 ]] || fail "the steps installed one of two packages"
	sudo chown nobody "$planted/1.0.0/planted.pkg"
	zsh -ec "$steps" >"$work/hand.log" 2>&1 || fail "the steps failed"

	version=$(serving) || fail "the service is down"
	sudo rm -rf /usr/local/.widget-update-planted
	[[ $version == 1.0.0 ]] || fail "$version is running after the recovery by hand"
	[[ $(receipt) == 1.0.0 ]] || fail "macOS has $(receipt) on record"
	schemas=$(sudo bash -c 'cat "$0"/part*/schema | sort -u | tr -d "\n"' "$data")
	[[ $schemas == 1 ]] || fail "1.0.0 runs on state of schema $schemas"
	before=$(sudo find /usr/local /var/db -maxdepth 3 -path '*/.widget-update-replaced-data/before')
	[[ $(sudo cat "$data/part1/note") == 4 && $(sudo cat "$before/part1/note") == 1 ]] || fail "the data are not as they were, or the copy from before the update is not in '$before'"
	grep -qF "$before" "$work/hand.log" || fail "the updater did not say where the copy is"
	left=$(sudo find /usr/local /var/db -maxdepth 3 -name '.widget-update-*' ! -name '.widget-update-replaced-data')
	[[ -z $left ]] || fail "the attempt was left behind: $left"
	echo "ok: with the data in $data, a release that cannot run was put right by hand"
done

# --- only the updater is ended --------------------------------------------------
# The Mac keeps running, and nobody does anything. The job that comes again every few
# minutes, here every ten seconds, brings the service back. It leaves its log alone while
# there is nothing to do.
clean_host
rm -rf "$work/releases"
build_package 1.0.0
build_package 2.0.0
sudo mkdir -p /opt && sudo cp -R "$work/releases" /opt/releases
sudo bash -c 'for i in $(seq 40); do mkdir -p "$0/part$i"; echo 1 >"$0/part$i/schema"; echo loose >"$0/part$i/access"; done' "$data"
as_root installer -target / -pkg "/opt/releases/v1.0.0/widget-1.0.0-darwin-$arch.pkg" >"$work/install.log" 2>&1 || fail "1.0.0 was not installed"
[[ $(serving) == 1.0.0 ]] || fail "1.0.0 did not come up"
settle_log=/var/log/widget-settle.log
sudo rm -f "$settle_log"
sudo tee "$settle_plist" >/dev/null <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>com.widget.settle</string>
	<key>ProgramArguments</key><array><string>$install_dir/widget</string><string>settle</string></array>
	<key>RunAtLoad</key><true/>
	<key>StartInterval</key><integer>10</integer>
	<key>StandardOutPath</key><string>$settle_log</string>
	<key>StandardErrorPath</key><string>$settle_log</string>
</dict>
</plist>
PLIST
sudo launchctl bootstrap system "$settle_plist"
runs() { sudo launchctl print system/com.widget.settle | sed -n 's/^[[:space:]]*runs = //p'; }
written() { sudo cat "$settle_log" 2>/dev/null | wc -l | tr -d ' '; }
# quiet waits until the job has come three more times without a word, and the service is up.
quiet() {
	local first lines
	for _ in $(seq 12); do
		first=$(runs) lines=$(written)
		for _ in $(seq 60); do
			(($(runs) < first + 3)) || break
			sleep 1
		done
		(($(runs) >= first + 3)) || fail "the job does not come again"
		if (($(written) == lines)) && serving >/dev/null; then return 0; fi
	done
	return 1
}
quiet || fail "the job is not quiet with nothing to do"
(($(written) == 0)) || fail "the job wrote to its log with nothing to do"

latest v2.0.0
as_root /usr/local/bin/widget update >"$work/update.log" 2>&1 &
for _ in $(seq 1200); do
	sudo launchctl print system/com.widget >/dev/null 2>&1 || break
	sleep 0.05
done
sudo pkill -KILL -xf '/usr/local/bin/widget update' || fail "the update ended before it was cut off"
wait || true
latest v1.0.0
quiet || fail "the service did not come back by itself"
sudo cp "$settle_log" "$work/settle.log" && sudo chmod a+r "$work/settle.log"
version=$(serving) || fail "the service is down"
[[ $version == [12].0.0 && $(receipt) == "$version" ]] || fail "$version is running, and macOS has $(receipt) on record"
schemas=$(sudo bash -c 'cat "$0"/part*/schema | sort -u | tr -d "\n"' "$data")
[[ $schemas == "${version%%.*}" ]] || fail "$version runs on state of schema $schemas"
[[ -s $work/settle.log ]] || fail "the job brought the service back without a word"
cat "$work/settle.log"
echo "ok: only the updater was ended, and $version runs without a person"
