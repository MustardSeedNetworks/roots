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
#
# HOST=vm uses a virtual machine from the distribution's cloud image instead,
# and kills QEMU. The guest then also loses what it had not written to its disk
# yet, as in a power cut, which a container never does. It needs KVM.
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
cleanup() {
	$engine rm -f -t 0 "$host" >/dev/null 2>&1 || true
	[[ ! -s $work/qemu.pid ]] || kill -KILL "$(cat "$work/qemu.pid")" 2>/dev/null || true
	rm -rf "$work"
}
trap cleanup EXIT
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
# The script writes beside the packages, and a rootful container made them.
chmod -R a+rwX /work/releases
BUILD
printf 'FROM %s\nRUN %s\nCMD ["/sbin/init"]\n' "$base" "$setup" | $engine build -q -t "$image" - >/dev/null
$engine run --rm -v "$work:/work:Z" "$image" bash /work/build.sh

# --- the host -----------------------------------------------------------------
if [[ ${HOST:-container} == vm ]]; then
	case $kind in
	deb)
		images=https://cloud-images.ubuntu.com/releases/26.04/release
		disk=ubuntu-26.04-server-cloudimg-amd64.img sums=SHA256SUMS
		;;
	rpm)
		images=https://dl.fedoraproject.org/pub/fedora/linux/releases/44/Cloud/x86_64/images
		disk=$(curl -fsSL "$images/" | grep -o 'Fedora-Cloud-Base-Generic-44-[0-9.]*\.x86_64\.qcow2' | head -1)
		sums=$(curl -fsSL "$images/" | grep -o 'Fedora-Cloud-44-[0-9.]*-x86_64-CHECKSUM' | head -1)
		;;
	esac
	curl -fsSL -o "$work/$disk" "$images/$disk"
	want=$(curl -fsSL "$images/$sums" | grep -F "$disk" | grep -oE '[0-9a-f]{64}' | head -1)
	[[ -n $want ]] && echo "$want  $work/$disk" | sha256sum -c --quiet
	ssh-keygen -q -t ed25519 -N '' -f "$work/key"
	printf '#cloud-config\ndisable_root: false\nssh_pwauth: false\nusers:\n  - name: root\n    ssh_authorized_keys: ["%s"]\n' \
		"$(cat "$work/key.pub")" >"$work/user-data"
	printf 'instance-id: widget\nlocal-hostname: widget\n' >"$work/meta-data"
	cloud-localds "$work/seed.img" "$work/user-data" "$work/meta-data"
	qemu-img resize -q "$work/$disk" 8G

	run() {
		ssh -q -i "$work/key" -p 2222 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
			-o ConnectTimeout=3 -o ServerAliveInterval=5 -o ServerAliveCountMax=3 root@127.0.0.1 "$(printf '%q ' "$@")"
	}
	host_start() {
		qemu-system-x86_64 -enable-kvm -cpu host -smp 2 -m 2048 -display none -daemonize -pidfile "$work/qemu.pid" \
			-drive "file=$work/run.qcow2,if=virtio" -drive "file=$work/seed.img,if=virtio,format=raw" \
			-nic user,model=virtio,hostfwd=tcp:127.0.0.1:2222-:22
	}
	host_cut() {
		kill -KILL "$(cat "$work/qemu.pid")"
		while kill -0 "$(cat "$work/qemu.pid")" 2>/dev/null; do sleep 0.1; done
	}
	host_fresh() {
		[[ ! -s $work/qemu.pid ]] || host_cut 2>/dev/null || true
		qemu-img create -q -f qcow2 -F qcow2 -b "$work/$disk" "$work/run.qcow2"
		host_start
		wait_up || return 1
		tar -C "$work" -cf - releases | run tar -C /opt -xf -
	}
	latest() { run bash -c "echo $1 >/opt/releases/latest"; }
else
	run() { $engine exec "$host" "$@"; }
	host_start() { $engine start "$host" >/dev/null; }
	host_cut() { $engine kill -s KILL "$host" >/dev/null; }
	host_fresh() {
		$engine rm -f -t 0 "$host" >/dev/null 2>&1 || true
		$engine run -d --name "$host" --systemd=always --privileged -v "$work/releases:/opt/releases:Z" "$image" >/dev/null
		wait_up
	}
	latest() { echo "$1" >"$work/releases/latest"; }
fi

fail() {
	echo "FAIL ($kind, target $target, killed after ${delay}s): $*" >&2
	run journalctl --no-pager -n 40 >&2 || true
	run bash -c 'ls -la /var/lib/ /var/lib/.widget* 2>/dev/null' >&2 || true
	exit 1
}
wait_up() {
	for _ in $(seq 180); do
		# "degraded" exits non-zero, and is up all the same.
		state=$(run systemctl is-system-running 2>/dev/null || true)
		[[ $state == running || $state == degraded ]] && return 0
		sleep 0.5
	done
	return 1
}

# start_host boots a fresh host with 1.0.0 installed on its own state.
start_host() {
	host_fresh || fail "the host did not boot"
	run bash -c 'for i in $(seq 40); do mkdir -p /var/lib/widget/part$i; echo 1 >/var/lib/widget/part$i/schema; echo loose >/var/lib/widget/part$i/access; done'
	run bash -c "$([[ $kind == deb ]] && echo 'dpkg -i /opt/releases/v1.0.0/*.deb' || echo 'rpm -U /opt/releases/v1.0.0/*.rpm') >/dev/null 2>&1"
	[[ $(serving) == 1.0.0 ]] || fail "1.0.0 did not come up"
	run sync
}

# cut_update starts the update to $target, or what $1 names instead, and cuts
# the host off after $delay.
cut_update() {
	latest "v$target"
	run systemd-run -q --unit widget-update /usr/bin/widget "${1:-update}"
	sleep "$delay"
	host_cut
	host_start
	wait_up || fail "the host did not boot again"
	# Nothing newer is on offer when the update is settled.
	latest v1.0.0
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

# --- one start each -------------------------------------------------------------
# The package's script starts the service. The updater must not do it again, or
# whoever has just come back is cut off.
starts() { run bash -c 'journalctl -b --no-pager -o cat _PID=1 | grep -c "^Started widget.service" || true'; }
start_host
latest v2.0.0
for step in "update 2.0.0" "rollback 1.0.0"; do
	before=$(starts)
	run /usr/bin/widget "${step% *}" >"$work/once.log" 2>&1 || { cat "$work/once.log" >&2 && fail "the ${step% *} failed"; }
	[[ $(serving) == "${step#* }" ]] || fail "the ${step% *} did not end on ${step#* }"
	started=$(($(starts) - before))
	((started == 1)) || fail "the ${step% *} started the service $started times"
	echo "ok: the ${step% *} started the service once"
done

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
echo "$kind on a ${HOST:-container}: $kills kills, $ended_old settled on the old release and $ended_new on the new one"

# --- a rollback, with access rules that were tightened since the update -------
# No release may come up on the older rules, whenever the host comes back.
for delay in 0.40 1.20 1.80 2.60 4.00 6.50; do
	target=2.0.0
	start_host
	latest v2.0.0
	run /usr/bin/widget update >"$work/settle.log" 2>&1 || { cat "$work/settle.log" >&2 && fail "2.0.0 was not installed"; }
	run bash -c 'for p in /var/lib/widget/part*; do echo strict >$p/access; done; rm -f /var/log/widget-served; sync'
	cut_update rollback
	run /usr/bin/widget update >"$work/settle.log" 2>&1 || { cat "$work/settle.log" >&2 && fail "the updater could not settle the rollback"; }
	check_settled
	run systemctl restart widget
	serving >/dev/null || fail "the service is down after the rollback"
	rules=$(run bash -c 'cut -d" " -f2 /var/log/widget-served | sort -u | tr "\n" " "')
	[[ $rules == "strict " ]] || fail "a release came up on the access rules: $rules"
	echo "ok: rollback killed after ${delay}s, settled on $version, only on the rules in force"
done

# --- the release that cannot run: the steps in docs/update-recovery.md --------
target=4.0.0 delay=6
start_host
cut_update
run /usr/bin/widget update >/dev/null 2>&1 && fail "the program that cannot run settled the update"
steps=$(./scripts/recovery-steps.sh "$([[ $kind == deb ]] && echo 'Debian and Ubuntu' || echo 'Fedora and RHEL')" widget 1.0.0)
# The host's only account is root, and it has no sudo.
run bash -ec "sudo() { \"\$@\"; }; $steps" >"$work/hand.log" 2>&1 || { cat "$work/hand.log" >&2 && fail "the steps failed"; }
check_settled
[[ $version == 1.0.0 ]] || fail "$version is running after the recovery by hand"
echo "ok: a release that cannot run was put right by hand"
