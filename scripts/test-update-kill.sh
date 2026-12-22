#!/usr/bin/env bash
# Kill a host in the middle of a real package update, many times, and check
# that the next run of the updater leaves one version's release on that
# version's state, running. Then do it once with a release whose program cannot
# run at all, and put the host right by hand as docs/update-recovery.md says.
#
#   scripts/test-update-kill.sh deb|rpm [kills]
#
# The host is a container running systemd. `kill` sends it SIGKILL, which stops
# every process at once, dpkg or rpm included, and starting it again boots it.
# What this cannot show is data the kernel had not written to the disk yet.
#
# Needs podman and Go. ENGINE="sudo podman" runs the containers as root.
set -euo pipefail

kind=${1:?usage: test-update-kill.sh deb|rpm [kills]}
kills=${2:-12}
engine=${ENGINE:-podman}
cd "$(dirname "$0")/.."

case $kind in
deb) base=docker.io/library/ubuntu:26.04 setup='apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq systemd systemd-sysv curl procps >/dev/null' ;;
rpm) base=registry.fedoraproject.org/fedora:44 setup='dnf install -y -q systemd curl procps-ng rpm-build >/dev/null' ;;
*) echo "unknown package kind: $kind" >&2 && exit 2 ;;
esac
image=widget-kill-$kind
host=widget-kill-$kind-$$
work=$(mktemp -d)
trap '$engine rm -f -t 0 "$host" >/dev/null 2>&1 || true; rm -rf "$work"' EXIT
trap 'exit 143' TERM
trap 'exit 130' INT

# --- three releases: 1 works, 2 works, 3 never comes up -----------------------
for release in 1.0.0: 2.0.0: 3.0.0:yes; do
	version=${release%%:*}
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -buildvcs=false \
		-ldflags "-X main.version=$version -X main.broken=${release#*:}" \
		-o "$work/bin/$version/widget" ./pkg/update/testdata/killtest
done
# 4 is no program at all.
mkdir -p "$work/bin/4.0.0" && echo 'not a program' >"$work/bin/4.0.0/widget" && chmod 755 "$work/bin/4.0.0/widget"
cat >"$work/widget.service" <<'UNIT'
[Unit]
Description=Widget
StartLimitIntervalSec=0
[Service]
ExecStart=/usr/bin/widget serve
Restart=on-failure
RestartSec=1
[Install]
WantedBy=multi-user.target
UNIT
# The package scripts take their time, so that a kill can land inside them, and
# the payload is big enough for one to land while it is unpacked.
head -c 25000000 /dev/urandom >"$work/payload"
cat >"$work/build.sh" <<'BUILD'
set -eu
for version in 1.0.0 2.0.0 3.0.0 4.0.0; do
	out=/work/releases/v$version && mkdir -p "$out"
	root=/tmp/pkg-$version && mkdir -p "$root/usr/bin" "$root/usr/lib/systemd/system" "$root/usr/share/widget"
	cp "/work/bin/$version/widget" "$root/usr/bin/widget"
	cp /work/widget.service "$root/usr/lib/systemd/system/"
	cp /work/payload "$root/usr/share/widget/payload" && echo "$version" >>"$root/usr/share/widget/payload"
	post='sleep 1; systemctl daemon-reload || true; systemctl enable widget || true; systemctl restart widget || true; sleep 1'
	if command -v rpmbuild >/dev/null; then
		{
			printf 'Name: widget\nVersion: %s\nRelease: 1\nSummary: w\nLicense: none\nBuildArch: x86_64\n' "$version"
			printf '%%global __os_install_post %%{nil}\n%%global debug_package %%{nil}\n%%description\nw\n'
			printf '%%pre\nsleep 1\n%%post\n%s\n%%files\n/usr/bin/widget\n/usr/lib/systemd/system/widget.service\n/usr/share/widget\n' "$post"
		} >/tmp/w.spec
		rpmbuild -bb --quiet --buildroot "$root" --define "_rpmdir $out" --define '_build_name_fmt %%{NAME}-%%{VERSION}-%%{RELEASE}.%%{ARCH}.rpm' /tmp/w.spec
	else
		mkdir -p "$root/DEBIAN"
		printf 'Package: widget\nVersion: %s\nArchitecture: amd64\nMaintainer: w\nDescription: w\n' "$version" >"$root/DEBIAN/control"
		printf '#!/bin/sh\nsleep 1\n' >"$root/DEBIAN/preinst"
		printf '#!/bin/sh\n%s\n' "$post" >"$root/DEBIAN/postinst"
		chmod 755 "$root/DEBIAN/preinst" "$root/DEBIAN/postinst"
		dpkg-deb -b "$root" "$out/widget_${version}_amd64.deb" >/dev/null
	fi
done
BUILD
printf 'FROM %s\nRUN %s\nCMD ["/sbin/init"]\n' "$base" "$setup" | $engine build -q -t "$image" - >/dev/null
$engine run --rm -v "$work:/work:Z" "$image" bash /work/build.sh

run() { $engine exec "$host" "$@"; }
fail() {
	echo "FAIL ($kind, target $target, killed after ${delay}s): $*" >&2
	run journalctl --no-pager -n 40 >&2 || true
	run bash -c 'ls -la /var/lib/ /var/lib/.widget* 2>/dev/null' >&2 || true
	exit 1
}
wait_up() {
	for _ in $(seq 60); do
		# "degraded" exits non-zero, and is up all the same.
		state=$(run systemctl is-system-running 2>/dev/null || true)
		[[ $state == running || $state == degraded ]] && return 0
		sleep 0.5
	done
	return 1
}

# start_host boots a fresh host with 1.0.0 installed on its own state.
start_host() {
	$engine rm -f -t 0 "$host" >/dev/null 2>&1 || true
	$engine run -d --name "$host" --systemd=always --privileged -v "$work/releases:/opt/releases:Z" "$image" >/dev/null
	wait_up || fail "the container did not boot"
	run bash -c 'for i in $(seq 40); do mkdir -p /var/lib/widget/part$i; echo 1 >/var/lib/widget/part$i/schema; done'
	run bash -c "$([[ $kind == deb ]] && echo 'dpkg -i /opt/releases/v1.0.0/*.deb' || echo 'rpm -U /opt/releases/v1.0.0/*.rpm') >/dev/null 2>&1"
	[[ $(serving) == 1.0.0 ]] || fail "1.0.0 did not come up"
}

# cut_update starts the update to $target and cuts the host off after $delay.
cut_update() {
	echo "v$target" >"$work/releases/latest"
	run systemd-run -q --unit widget-update /usr/bin/widget update
	sleep "$delay"
	$engine kill -s KILL "$host" >/dev/null
	$engine start "$host" >/dev/null
	wait_up || fail "the container did not boot again"
	# Nothing newer is on offer when the update is settled.
	echo v1.0.0 >"$work/releases/latest"
}

serving() { run curl -fsS --retry 20 --retry-connrefused --retry-delay 1 http://127.0.0.1:9123/; }

# check_settled sets version to the release that is up, on state and in a
# package database that agree with it.
check_settled() {
	version=$(serving) || fail "the service is down"
	local schemas package want leftover
	schemas=$(run bash -c 'cat /var/lib/widget/part*/schema | sort -u | tr -d "\n"')
	if [[ $kind == deb ]]; then
		package=$(run dpkg-query -W -f '${Version} ${Status}' widget)
		want="$version install ok installed"
	else
		package=$(run rpm -q --qf '%{VERSION}\n' widget)
		want=$version
	fi
	[[ $version == [12].0.0 ]] || fail "$version is running"
	[[ $schemas == "${version%%.*}" ]] || fail "$version runs on state of schema $schemas"
	[[ $package == "$want" ]] || fail "the package manager says '$package', want '$want'"
	leftover=$(run bash -c 'ls -d /var/lib/.widget-update-*/attempt.json 2>/dev/null || true')
	[[ -z $leftover ]] || fail "an attempt is still open: $leftover"
}

ended_old=0 ended_new=0
for ((n = 0; n < kills; n++)); do
	target=$((n % 2 + 2)).0.0
	delay=$(awk -v n="$n" -v of="$kills" 'BEGIN { printf "%.2f", 0.15 + n * 9 / of }')
	start_host
	cut_update
	run /usr/bin/widget update >"$work/settle.log" 2>&1 || { cat "$work/settle.log" >&2 && fail "the updater could not settle it"; }
	check_settled
	[[ $version == 1.0.0 ]] && ended_old=$((ended_old + 1)) || ended_new=$((ended_new + 1))
	echo "ok: to $target, killed after ${delay}s, settled on $version"
done
echo "$kind: $kills kills, $ended_old settled on the old release and $ended_new on the new one"

# --- the release that cannot run: the steps in docs/update-recovery.md --------
target=4.0.0 delay=6
start_host
cut_update
run /usr/bin/widget update >/dev/null 2>&1 && fail "the program that cannot run settled the update"
if [[ $kind == deb ]]; then
	run bash -c 'dpkg -i /var/lib/.widget-update-*/1.0.0/*.deb' >"$work/hand.log" 2>&1 || { cat "$work/hand.log" >&2 && fail "dpkg refused the kept package"; }
else
	run bash -c 'rpm -U --oldpackage --replacepkgs /var/lib/.widget-update-*/1.0.0/*.rpm' >"$work/hand.log" 2>&1 || { cat "$work/hand.log" >&2 && fail "rpm refused the kept package"; }
fi
run /usr/bin/widget update >"$work/settle.log" 2>&1 || { cat "$work/settle.log" >&2 && fail "the release put back could not settle it"; }
check_settled
[[ $version == 1.0.0 ]] || fail "$version is running after the recovery by hand"
echo "ok: a release that cannot run was put right by hand"
