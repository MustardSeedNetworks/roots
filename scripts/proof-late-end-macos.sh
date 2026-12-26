#!/usr/bin/env bash
# A service that takes long to end, with real packages and launchd: an update or a
# rollback gives up on stopping it, and the service has to run again afterwards.
#
# It installs a package and a launchd service: a GitHub runner only.
set -euo pipefail
cd "$(dirname "$0")/.."

[[ $(uname) == Darwin ]] || { echo "this runs on macOS only" >&2 && exit 2; }
[[ ${CI:-} == true ]] || { echo "this installs a package and a service; set CI=true on a Mac you can throw away" >&2 && exit 2; }

install_dir=/usr/local/widget
arch=$(go env GOARCH)
work=$(mktemp -d)
clean_host() {
	sudo launchctl bootout system/com.widget 2>/dev/null || true
	sudo rm -rf "$install_dir" /usr/local/.widget-* /var/db/.widget-* /usr/local/bin/widget \
		/Library/LaunchDaemons/com.widget.plist /opt/releases /var/log/widget-served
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
	local version=$1 ending=$2 root=$work/root scripts=$work/scripts out=$work/releases/v$1
	rm -rf "$root" "$scripts" && mkdir -p "$root$install_dir/launchd" "$scripts" "$out"
	if [[ $version == 4.0.0 ]]; then
		echo 'not a program' >"$root$install_dir/widget"
	else
		CGO_ENABLED=0 go build -buildvcs=false -ldflags "-X main.version=$version -X main.dataDir=$data -X main.ending=$ending" \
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
	<key>ExitTimeOut</key><integer>0</integer>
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
serving() { curl -fsS --retry 30 --retry-connrefused --retry-delay 1 http://127.0.0.1:9123/; }
receipt() { pkgutil --pkg-info com.widget.pkg | sed -n 's/^version: //p'; }
latest() { echo "$1" | sudo tee /opt/releases/latest >/dev/null; }


data=$install_dir/data
loaded() { sudo launchctl print system/com.widget >/dev/null 2>&1; }
say() { echo "$(date +%T) $*"; }
# prepare ENDING-OF-1.0.0 ENDING-OF-2.0.0
prepare() {
	clean_host; rm -rf "$work/releases"
	build_package 1.0.0 "$1"; build_package 2.0.0 "$2"
	sudo mkdir -p /opt && sudo cp -R "$work/releases" /opt/releases
	sudo bash -c 'for i in $(seq 40); do mkdir -p "$0/part$i"; echo 1 >"$0/part$i/schema"; echo loose >"$0/part$i/access"; done' "$data"
	as_root installer -target / -pkg "/opt/releases/v1.0.0/widget-1.0.0-darwin-$arch.pkg" >"$work/install.log" 2>&1 || fail "1.0.0 was not installed"
	[[ $(serving) == 1.0.0 ]] || fail "1.0.0 did not come up"
}
gives_up() { say "$*"; if as_root widget "$1" >"$work/run.log" 2>&1; then fail "widget $1 did not give up"; fi; cat "$work/run.log"; say "it gave up"; sudo launchctl print system/com.widget 2>&1 | grep -m1 'state =' || echo "not loaded"; }
ends() { for _ in $(seq 300); do loaded || { say "launchd has let go of the service"; return; }; sleep 1; done; fail "the service never ended"; }
runs() { local v; v=$(serving) || fail "$2: the service is down"; [[ $v == "$1" ]] || fail "$2: $v runs, want $1"; say "ok: $2: $v runs"; }
bad=0
one() { say "=== $1"; if (trap - EXIT; set -e; "$1"); then say "PASS $1"; else say "FAIL $1"; bad=$((bad + 1)); fi; }

a_little_late() {
	prepare 80 0; latest v2.0.0
	gives_up update
	runs 1.0.0 "right after the update that gave up"
}
much_too_late() {
	prepare 200 0; latest v2.0.0
	gives_up update
	ends
	loaded && fail "it is loaded already, so the next run proves nothing"
	latest v1.0.0
	as_root widget update >"$work/next.log" 2>&1 || true
	cat "$work/next.log"
	runs 1.0.0 "after the next run"
}
rollback_too_late() {
	prepare 0 200; latest v2.0.0
	as_root widget update >"$work/update.log" 2>&1 || fail "the update failed"
	runs 2.0.0 "after the update"
	gives_up rollback
	ends
	as_root widget update >"$work/next.log" 2>&1 || true
	cat "$work/next.log"
	loaded || fail "the service is not loaded after the next run"
	runs "$(sudo cat "$data"/part1/schema | tr -d '\n').0.0" "after the next run"
}
# measure LIMIT: how long launchd leaves a service that ignores SIGTERM, 150 s at most.
measure() {
	local plist=/Library/LaunchDaemons/com.widget-measure.plist limit='' t0 last='' state pid
	[[ $1 == default ]] || limit="<key>ExitTimeOut</key><integer>$1</integer>"
	printf '%s\n' '#!/bin/bash' "trap '' TERM" 'while :; do sleep 1; done' | sudo tee /usr/local/bin/widget-measure >/dev/null; sudo chmod 755 /usr/local/bin/widget-measure
	printf '<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict><key>Label</key><string>com.widget-measure</string><key>ProgramArguments</key><array><string>/usr/local/bin/widget-measure</string></array><key>RunAtLoad</key><true/>%s</dict></plist>' "$limit" | sudo tee "$plist" >/dev/null
	sudo launchctl bootstrap system "$plist"; sleep 3; pid=$(pgrep -f widget-measure | head -1)
	sudo launchctl print system/com.widget-measure | grep -E 'exit timeout|state =' | head -2
	t0=$(date +%s); sudo launchctl bootout system/com.widget-measure; echo "  bootout ended with $? after $(($(date +%s) - t0)) s"
	while (($(date +%s) - t0 < 150)); do
		state=$(sudo launchctl print system/com.widget-measure 2>/dev/null | grep -m1 'state =' || echo unloaded)
		[[ $state == "$last" ]] || echo "  limit $1, after $(($(date +%s) - t0)) s: $state"; last=$state
		[[ $state != unloaded ]] || break; sleep 1
	done
	sudo pkill -KILL -f widget-measure || true; sleep 3; sudo rm -f "$plist" /usr/local/bin/widget-measure
}
sw_vers
for limit in default 300 0; do say "=== measure $limit"; (trap - EXIT; set +e; measure $limit); done
one a_little_late
one much_too_late
one rollback_too_late
echo "DONE: $bad failed"
[[ $bad == 0 ]]
