#!/usr/bin/env bash
# Kill a host in the middle of a real package update, many times, and check
# that the next run of the updater leaves one version's release on that
# version's state, running. Then do it once with a release whose program changes
# the data and does nothing else, and put the host right by hand as
# docs/update-recovery.md says.
#
#   scripts/test-update-kill.sh deb|rpm [kills]
#
# The host is a container running systemd. `kill` sends it SIGKILL, which stops
# every process at once, dpkg or rpm included, and starting it again boots it.
#
# HOST=vm uses a virtual machine from the distribution's cloud disk instead,
# and kills QEMU. The guest then also loses what it had not written to its disk
# yet, as in a power cut, which a container never does. It needs KVM.
#
# PART=2/3 runs every third scenario, from the second on, so that machines can
# share them out.
#
# The hosts are built in MustardSeedNetworks/.github (tools/update-hosts) and
# pulled by digest, not from the distributions' mirrors.
#
# Needs podman and Go. ENGINE="sudo podman" runs the containers as root.
set -euo pipefail

kind=${1:?usage: test-update-kill.sh deb|rpm [kills]}
kills=${2:-12}
engine=${ENGINE:-podman}
part=${PART:-1/1}
if [[ ! $part =~ ^([1-9])/([1-9])$ ]] || ((BASH_REMATCH[1] > BASH_REMATCH[2])); then
	echo "unknown part: $part" >&2 && exit 2
fi
nth=${BASH_REMATCH[1]} parts=${BASH_REMATCH[2]} scenario=0
cd "$(dirname "$0")/.."

hosts=ghcr.io/mustardseednetworks/ci-linux
case $kind in
deb)
	image=$hosts:update-host-ubuntu-10f30fba71def2dc614d498314e2373cf5a24608@sha256:c0111381a3ecf2c619526384ab02d9872a02abf1e171e1ef8de5dbb55fdcb2c4
	disk=$hosts:update-host-ubuntu-disk-10f30fba71def2dc614d498314e2373cf5a24608@sha256:a69b49801307df3ced21585150623f0e56e9183d2078ac48fdfd973db04f4ea7
	;;
rpm)
	image=$hosts:update-host-fedora-10f30fba71def2dc614d498314e2373cf5a24608@sha256:3743995b55f76166b7e56aefd9c3e4162ee35bb84efc6983f6558b2f54399500
	disk=$hosts:update-host-fedora-disk-10f30fba71def2dc614d498314e2373cf5a24608@sha256:01982e7a4561586d1597489b34294d995fb4c77eb80b0b2d7342298005d8ea9a
	;;
*) echo "unknown package kind: $kind" >&2 && exit 2 ;;
esac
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

# --- the releases: 1 and 2 work, 3 never serves, 5 serves and is never healthy --
for release in 1.0.0: 2.0.0: 3.0.0:never-serves 5.0.0:never-healthy; do
	version=${release%%:*}
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -buildvcs=false \
		-ldflags "-X main.version=$version -X main.broken=${release#*:}" \
		-o "$work/bin/$version/widget" ./pkg/update/testdata/killtest
done
# 4 changes the data as a service, in a way that 1 does not notice. As an updater it is no use.
mkdir -p "$work/bin/4.0.0"
cat >"$work/bin/4.0.0/widget" <<'BROKEN'
#!/bin/sh
[ "$1" != serve ] || echo 4 >/var/lib/widget/part1/note
exit 1
BROKEN
chmod 755 "$work/bin/4.0.0/widget"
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
for version in 1.0.0 2.0.0 3.0.0 4.0.0 5.0.0; do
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
# Somebody else's package, whose script keeps the package manager busy while /run/hold is there.
hold='touch /run/holding; while [ -e /run/hold ]; do sleep 0.2; done'
mkdir -p /work/releases/hold
if command -v rpmbuild >/dev/null; then
	printf 'Name: hold\nVersion: 1\nRelease: 1\nSummary: h\nLicense: none\nBuildArch: x86_64\n%%description\nh\n%%pre\n%s\n%%files\n' "$hold" >/tmp/h.spec
	rpmbuild -bb --quiet --define '_rpmdir /work/releases/hold' --define '_build_name_fmt hold.rpm' /tmp/h.spec
else
	mkdir -p /tmp/hold/DEBIAN
	printf 'Package: hold\nVersion: 1\nArchitecture: amd64\nMaintainer: w\nDescription: h\n' >/tmp/hold/DEBIAN/control
	printf '#!/bin/sh\n%s\n' "$hold" >/tmp/hold/DEBIAN/preinst && chmod 755 /tmp/hold/DEBIAN/preinst
	dpkg-deb -b /tmp/hold /work/releases/hold/hold.deb >/dev/null
fi
# The script writes beside the packages, and a rootful container made them.
chmod -R a+rwX /work/releases
BUILD
$engine run --rm -v "$work:/work:Z" "$image" bash /work/build.sh

# --- the host -----------------------------------------------------------------
if [[ ${HOST:-container} == vm ]]; then
	from=$($engine create "$disk" none)
	$engine cp "$from:/disk.qcow2" - | tar -C "$work" -xf -
	$engine rm "$from" >/dev/null
	ssh-keygen -q -t ed25519 -N '' -f "$work/key"
	printf '#cloud-config\ndisable_root: false\nssh_pwauth: false\nusers:\n  - name: root\n    ssh_authorized_keys: ["%s"]\n' \
		"$(cat "$work/key.pub")" >"$work/user-data"
	printf 'instance-id: widget\nlocal-hostname: widget\n' >"$work/meta-data"
	cloud-localds "$work/seed.img" "$work/user-data" "$work/meta-data"
	qemu-img resize -q "$work/disk.qcow2" 8G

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
		qemu-img create -q -f qcow2 -F qcow2 -b "$work/disk.qcow2" "$work/run.qcow2"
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

target=none delay=0 linked='' change=
fail() {
	echo "FAIL ($kind, target $target, killed after ${change:-${delay}s}): $*" >&2
	run journalctl --no-pager -n 40 >&2 || true
	run bash -c 'ls -la /var/lib/ /var/lib/.widget* /srv/data/ /srv/data/.widget* 2>/dev/null' >&2 || true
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

# start_host boots a fresh host with 1.0.0 installed on its own state. With $linked that is
# in a folder elsewhere, and root's link leads there.
start_host() {
	host_fresh || fail "the host did not boot"
	[[ -z $linked ]] || run bash -c 'mkdir -p /srv/data/widget && ln -s /srv/data/widget /var/lib/widget'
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

# serving says which release answers, once one does.
serving() {
	run bash -c 'for _ in $(seq 40); do
		curl -fsS -m 5 --cacert /var/lib/widget-certs/server.crt https://localhost:9123/ 2>/tmp/curl.err && exit 0
		sleep 0.5
	done
	cat /tmp/curl.err >&2 && exit 1'
}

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
	leftover=$(run bash -c 'ls -d /var/lib/.widget-update-*/attempt.json /srv/data/.widget-update-*/attempt.json 2>/dev/null || true')
	[[ -z $leftover ]] || fail "an attempt is still open: $leftover"
}

# ours says whether the next scenario belongs to this part.
ours() {
	scenario=$((scenario + 1))
	(((scenario - nth) % parts == 0))
}

# --- one start each -------------------------------------------------------------
# The package's script starts the service. The updater must not do it again, or
# whoever has just come back is cut off.
starts() { run bash -c 'journalctl -b --no-pager -o cat _PID=1 | grep -c "^Started widget.service" || true'; }
started_once() {
	local step before started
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
}
if ours; then started_once; fi

ended_old=0 ended_new=0
for ((n = 0; n < kills; n++)); do
	ours || continue
	target=$((n % 2 + 2)).0.0
	delay=$(awk -v n="$n" -v of="$kills" 'BEGIN { printf "%.2f", 0.15 + n * 9 / of }')
	start_host
	cut_update
	run /usr/bin/widget update >"$work/settle.log" 2>&1 || { cat "$work/settle.log" >&2 && fail "the updater could not settle it"; }
	check_settled
	[[ $version == 1.0.0 ]] && ended_old=$((ended_old + 1)) || ended_new=$((ended_new + 1))
	echo "ok: to $target, killed after ${delay}s, settled on $version"
done
echo "$kind on a ${HOST:-container}: $((ended_old + ended_new)) of $kills kills, $ended_old settled on the old release and $ended_new on the new one"

# --- the data folder is an administrator's link ----------------------------------
linked=yes
for delay in 1.20 3.20 5.20; do
	ours || continue
	target=3.0.0
	start_host
	cut_update
	run /usr/bin/widget update >"$work/settle.log" 2>&1 || { cat "$work/settle.log" >&2 && fail "the updater could not settle it behind the link"; }
	check_settled
	[[ $(run readlink /var/lib/widget) == /srv/data/widget ]] || fail "the link is not what it was"
	[[ $version == 1.0.0 ]] || fail "$version is running, and $target never serves"
	echo "ok: behind a link, killed after ${delay}s, settled on $version"
done
linked=

# --- a rollback, with access rules that were tightened since the update -------
# No release may come up on the older rules, whenever the host comes back.
for delay in 0.40 1.20 1.80 2.60 4.00 6.50; do
	ours || continue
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

# --- whether the new release has answered --------------------------------------
# 3.0.0 is cut off before it has answered anyone, and 5.0.0 after. Neither comes up
# when the update is settled. With room for a copy of the data both are undone, and
# what 5.0.0 saved is in that copy. Without it only the first is: 5.0.0 stays until
# there is room, since its data would be lost.

# reached waits, for $2 tries, until the update that runs has got as far as $1 looks for.
reached() {
	for _ in $(seq "${2:-100}"); do
		run bash -c "$1" >/dev/null 2>&1 && return 0
		sleep 0.2
	done
	return 1
}

# fill_disk takes all the room there is, root's too.
fill_disk='mkdir -p /var/full; n=$(ls /var/full | wc -l)
for size in 1G 64M 1M 64K 4K; do while fallocate -l $size /var/full/$((n += 1)) 2>/dev/null; do :; done; done
sync; ! head -c 4M /dev/zero >/var/full/more 2>/dev/null'

# A full disk makes dpkg fail, and the update is then undone at once.
fill_after_dpkg() {
	reached '! pgrep -x dpkg' || fail "dpkg does not end"
	run bash -c "$fill_disk" || fail "the disk could not be filled"
}

settle() { run /usr/bin/widget update >"$work/settle.log" 2>&1; }
said() { grep -qF "$1" "$work/settle.log" || { cat "$work/settle.log" >&2 && fail "the updater did not say: $1"; }; }
said_not() { ! grep -qF "$1" "$work/settle.log" || { cat "$work/settle.log" >&2 && fail "the updater said: $1"; }; }

# make_the_room_named leaves free what the updater saw and what it asked for on top, and no
# more. The disk is filled first: the program that ran the update takes room until it ends,
# and what a cut or a stopped program gives back would hide a number that is too small.
make_the_room_named() {
	local named mb
	named=$(grep -oE '[^ ]+ has [0-9]+ MB free and this needs [0-9]+ MB there.*free at least [0-9]+ MB more' "$work/settle.log" | head -1)
	mb=$(sed -nE 's/.* this needs ([0-9]+) MB there.*/\1/p' <<<"$named")
	[[ -n $mb ]] || { cat "$work/settle.log" >&2 && fail "the updater did not say how much room it needs"; }
	run bash -c "$fill_disk" || fail "the disk could not be filled again"
	run bash -c "file=\$(ls -S /var/full/* | head -1); [ \$(stat -c %s \$file) -ge \$(($mb << 20)) ] && truncate -s -${mb}M \$file && sync" ||
		fail "$mb MB could not be freed"
	echo "$named; now $mb MB are free"
}

saved_somewhere() {
	run bash -c "grep -rqx --include=saved $target /var/lib/widget /var/lib/.widget-*" ||
		{ cat "$work/settle.log" >&2 && fail "DATA LOST: what $target saved is nowhere, $1"; }
}

# undone checks that the update to $target was undone, and what became of what it saved.
undone() {
	# First of all: nothing that is checked later may hide this.
	[[ $1 != answered ]] || saved_somewhere "after the update was undone"
	check_settled
	[[ $version == 1.0.0 ]] || fail "$version is running, and $target was to be undone"
	# An undoing that was cut off can have got as far as 1.0.0.
	[[ -n ${2:-} ]] || said "update to $target failed and 1.0.0 was restored"
	if [[ $1 == answered ]]; then
		said "it had begun to serve: what was saved since the update began is in that copy"
	else
		said_not "it had begun to serve"
	fi
}

cut_when_answered() {
	local answered=$1 disk=$2 undoing=${3:-} mark=/var/lib/widget/update-unanswered.json
	target=3.0.0 delay=0
	[[ $answered != answered ]] || target=5.0.0
	start_host
	run bash -c 'head -c 30000000 /dev/urandom >/var/lib/widget/ballast; sync'
	latest "v$target"
	[[ -n $undoing ]] || run touch /run/widget-patient
	run systemd-run -q --unit widget-update /usr/bin/widget update
	if [[ $answered == answered ]]; then
		reached "[ \"\$(cat /var/lib/widget/saved)\" = $target ] && ! [ -e $mark ]" || fail "$target did not answer"
		[[ -z $undoing ]] || reached "[ -e /var/lib/.widget-update-*/state.restoring ]" || fail "the update to $target is not being undone"
	else
		reached "journalctl -b --no-pager -u widget | grep -q 'this release never comes up' && [ -e $mark ]" || fail "$target has no mark"
	fi
	latest v1.0.0
	[[ $disk != full ]] || fill_after_dpkg
	run sync
	[[ $(run systemctl is-active widget-update) == active ]] || fail "the update ended before it was cut off"
	host_cut
	host_start
	wait_up || fail "the host did not boot again"
	: >"$work/settle.log"
	[[ $answered != answered ]] || saved_somewhere "after the cut"
	if [[ $disk == full && $answered == answered ]]; then
		! settle || { cat "$work/settle.log" >&2 && fail "the data of a release that had answered were given up"; }
		said "the data is not replaced, because no copy of it could be made"
		[[ $(serving) == 5.0.0 ]] || fail "5.0.0 does not serve any more"
		[[ $(run cat /var/lib/widget/saved) == 5.0.0 ]] || fail "what 5.0.0 saved is gone"
		make_the_room_named
	fi
	settle || { cat "$work/settle.log" >&2 && fail "the updater could not settle it"; }
	undone "$answered" "$undoing"
	echo "ok: $target had $answered when it was killed${undoing:+ while it was undone}, on a disk with $disk, and was undone"
}

# Without a cut the run that installed 5.0.0 keeps its data too: it leaves 5.0.0 on until
# there is room.
undone_when_there_is_room() {
	local log=/run/widget-update.log # the journal may have no room
	target=5.0.0 delay=0
	start_host
	run bash -c 'head -c 30000000 /dev/urandom >/var/lib/widget/ballast; sync'
	latest "v$target"
	run systemd-run -q --unit widget-update -p "StandardOutput=append:$log" -p "StandardError=append:$log" /usr/bin/widget update
	reached "[ \"\$(cat /var/lib/widget/saved)\" = $target ] && ! [ -e /var/lib/widget/update-unanswered.json ]" || fail "$target did not answer"
	fill_after_dpkg
	reached '! systemctl is-active -q widget-update' 600 || fail "the update does not end"
	run cat "$log" >"$work/settle.log"
	saved_somewhere "after the update"
	said "the data is not replaced, because no copy of it could be made"
	said "The undoing waits for that room"
	[[ $(serving) == "$target" ]] || fail "$target does not serve any more"
	make_the_room_named
	latest v1.0.0
	settle || { cat "$work/settle.log" >&2 && fail "the updater could not settle it"; }
	undone answered
	echo "ok: $target had answered, was kept while the disk was full, and was undone with room"
}
if ours; then cut_when_answered "not answered" room; fi
if ours; then cut_when_answered answered room; fi
if ours; then cut_when_answered answered room undoing; fi
# btrfs, on the other machine, shares the blocks of a copy, which then always fits.
if [[ $kind == deb && ${HOST:-container} == vm ]]; then
	if ours; then cut_when_answered "not answered" full; fi
	if ours; then cut_when_answered answered full; fi
	if ours; then undone_when_there_is_room; fi
fi

# --- after each change to the updater's records ---------------------------------
# 3.0.0 is installed and undone, and the host is cut off once at each change. "named"
# puts the names on the disk first, so what the updater did not flush is an empty file.
# Only a virtual machine loses anything. The rounds share a host.
cut_at_each_record() {
	local at=$1 step=$2 how=$3 cuts=0
	target=3.0.0
	start_host
	for (( ; ; at += step)); do
		change="change $at, $how"
		run bash -c "rm -rf /var/lib/.widget-*; find /var/lib/widget -maxdepth 1 -name 'update-*' -delete; echo '$at $how' >/run/widget-cut-at; sync"
		latest "v$target"
		run systemctl reset-failed widget-update 2>/dev/null || true
		run systemd-run -q --unit widget-update /usr/bin/widget update
		reached '[ -e /run/widget-cut-now ] || ! systemctl is-active -q widget-update' 600 || fail "the update neither stopped nor ended"
		run test -e /run/widget-cut-now || break
		host_cut
		host_start
		wait_up || fail "the host did not boot again"
		latest v1.0.0
		settle || { cat "$work/settle.log" >&2 && fail "the updater could not settle it"; }
		check_settled
		[[ $version == 1.0.0 ]] || fail "$version is running"
		cuts=$((cuts + 1))
	done
	((cuts > 0)) || fail "there was nothing to cut at"
	change=
	echo "ok: cut off at $cuts changes to the records from change $1 on, every ${step}th, $how"
}
if [[ ${HOST:-container} == vm ]]; then
	for how in named plain; do
		for first in 1 2 3; do
			if ours; then cut_at_each_record "$first" 3 "$how"; fi
		done
	done
fi

# --- before anything is installed -----------------------------------------------
# The service runs on after the cut and saves. When the update is settled, the service does
# not come up until its package is put on again. The copy from before is the older one then.
saved_after_the_cut() {
	target=3.0.0 change="before the installation"
	start_host
	run bash -c 'echo untouched >/run/widget-cut-at'
	latest "v$target"
	run systemd-run -q --unit widget-update /usr/bin/widget update
	reached '[ -e /run/widget-cut-now ]' 600 || fail "the update did not stop before the installation"
	run bash -c '[ -e /var/lib/.widget-update-*/untouched.json ]' || fail "the mark is not there"
	run sync
	host_cut
	host_start
	wait_up || fail "the host did not boot again"
	latest v1.0.0
	[[ $(serving) == 1.0.0 ]] || fail "1.0.0 does not serve after the cut"
	run bash -c 'echo since >/var/lib/widget/part1/note
		sed -i s,^ExecStart=.*,ExecStart=/bin/false, /usr/lib/systemd/system/widget.service
		systemctl daemon-reload; systemctl stop widget; sync'
	settle || { cat "$work/settle.log" >&2 && fail "the updater could not settle it"; }
	check_settled
	[[ $version == 1.0.0 ]] || fail "$version is running"
	[[ $(run cat /var/lib/widget/part1/note) == since ]] ||
		{ cat "$work/settle.log" >&2 && fail "DATA LOST: what 1.0.0 saved after the cut is not live"; }
	change=
	echo "ok: cut off before the installation, and what was saved since is live"
}
if ours; then saved_after_the_cut; fi

# --- only the updater is ended --------------------------------------------------
# The host keeps running, and nobody does anything. The run that comes again every few
# minutes, here seconds, has to bring the service back. With nothing to do it leaves no
# line in the journal, and otherwise the program's own words are there.
repeat_settle() {
	run bash -c 'cat >/etc/systemd/system/widget-settle.service <<UNIT
[Service]
Type=oneshot
ExecStart=/usr/bin/widget settle
LogLevelMax=notice
SyslogLevel=notice
UNIT
cat >/etc/systemd/system/widget-settle.timer <<UNIT
[Timer]
OnBootSec=1s
OnUnitInactiveSec=5s
AccuracySec=1s
UNIT
systemctl daemon-reload && systemctl start widget-settle.timer'
	for _ in $(seq 40); do
		run test -e /var/lib/.widget-updating/settling.json && return 0
		sleep 0.5
	done
	fail "the repeated run did not come"
}
settle_lines() { run journalctl -q --no-pager -o cat -u widget-settle; }
settle_runs() { run systemctl show widget-settle -p ExecMainStartTimestampMonotonic --value; }
updater_ended() {
	local verb=$1 down=0 quiet=0 lines first
	start_host
	if [[ $verb == rollback ]]; then
		latest v2.0.0
		run /usr/bin/widget update >"$work/settle.log" 2>&1 || { cat "$work/settle.log" >&2 && fail "2.0.0 was not installed"; }
	fi
	repeat_settle
	latest "v$target"
	run systemd-run -q --unit widget-update /usr/bin/widget "$verb"
	sleep "$delay"
	run systemctl kill -s KILL widget-update 2>/dev/null || true
	latest v1.0.0
	run systemctl is-active -q widget || down=1
	# It is finished when a whole run has come and gone with the service up and no new line.
	for _ in $(seq 20); do
		first=$(settle_runs) lines=$(settle_lines | wc -l)
		sleep 12
		if run systemctl is-active -q widget && [[ $(settle_runs) != "$first" ]] && (($(settle_lines | wc -l) == lines)); then
			quiet=1 && break
		fi
	done
	((quiet == 1)) || { settle_lines >&2 && fail "the repeated run does not come to an end"; }
	check_settled
	((down == 0 || lines > 0)) || fail "the repeated run started the service without a word"
	was_down=$((was_down + down))
	echo "ok: only the updater ended, $verb after ${delay}s, down: $down, and $version runs without a person"
}
# end_package_command starts $1 and ends the updater inside its package command: "unchanged"
# while the program on the disk is still the earlier one, "replaced" right after the package
# manager has put the other one in its place, before the package's own script.
end_package_command() {
	run bash -c "program() { stat -c %i /usr/bin/widget; }
old=\$(program)
systemd-run -q --unit widget-update /usr/bin/widget $1
for _ in \$(seq 6000); do
	if [ $2 = replaced ]; then [ \"\$(program)\" = \"\$old\" ] || break; else ! pgrep -f '^$([[ $kind == deb ]] && echo 'dpkg -i' || echo 'rpm -U')' >/dev/null || break; fi
	sleep 0.01
done
systemctl kill -s KILL widget-update
[ $2 = replaced ] || [ \"\$(program)\" = \"\$old\" ]" || fail "the $1 was not ended with the program $2"
}
on_disk() { run bash -c '/usr/bin/widget 2>&1 | sed -n "s/.*version=\([0-9.]*\).*/\1/p"'; }
# answering says which release answers now, or "nothing".
answering() { run bash -c 'curl -fsS -m 5 --cacert /var/lib/widget-certs/server.crt https://localhost:9123/ 2>/dev/null || echo nothing'; }

# can_hold_packages gives the host a command after which another program changes packages, for
# as long as /run/hold is there.
can_hold_packages() {
	run bash -c "cat >/usr/local/bin/hold-packages <<'HOLD'
#!/bin/sh
touch /run/hold
systemd-run -q --unit hold-packages $([[ $kind == deb ]] && echo '/usr/bin/dpkg -i' || echo '/usr/bin/rpm -U') /opt/releases/hold/hold.$kind
while ! [ -e /run/holding ]; do sleep 0.1; done
HOLD
chmod 755 /usr/local/bin/hold-packages"
}

# Somebody installs another package while the $1 of widget waits to be finished. $2 is the point
# for end_package_command. $3 says whether they begin before the repeated run looks, or between
# that and its own command. $4 answers meanwhile: the release that ran before, on its own data,
# or one that this run has seen healthy, and otherwise nothing. No try is counted, the status
# says why it waits, and it is finished when they are done.
packages_busy() {
	local verb=$1 point=$2 when=$3 want=$4 log answer status
	change="the package command of the $verb, with the program $point"
	start_host
	if [[ $verb == rollback ]]; then
		latest v2.0.0
		run /usr/bin/widget update >"$work/settle.log" 2>&1 || { cat "$work/settle.log" >&2 && fail "2.0.0 was not installed"; }
	fi
	can_hold_packages
	latest "v$target"
	end_package_command "$verb" "$point"
	latest v1.0.0
	[[ $(answering) == nothing ]] || fail "the updater had not stopped the service"
	if [[ $when == before* ]]; then
		run hold-packages
	else
		# The updater's own command comes first in the path, and lets the other program go ahead.
		run bash -c "cat >/usr/local/bin/$([[ $kind == deb ]] && echo dpkg || echo rpm) <<'FIRST'
#!/bin/sh
case \$1 in -i | -U) [ -e /run/holding ] || hold-packages ;; esac
exec /usr/bin/\${0##*/} \"\$@\"
FIRST
chmod 755 /usr/local/bin/$([[ $kind == deb ]] && echo dpkg || echo rpm)"
	fi
	repeat_settle
	reached '[ -e /run/holding ]' || fail "the other program did not begin"
	sleep 20
	log=$(settle_lines)
	run bash -c '[ -e /run/hold ] && systemctl is-active -q hold-packages' || fail "the other program has ended"
	# rpm waits for the lock itself, once it was called, and the service with it.
	if [[ $kind == deb || $when == before* ]]; then
		answer=$(answering)
		[[ $answer == "$want" ]] || { echo "$log" >&2 && fail "$answer answers while another program changes packages, want $want; the program on the disk is $(on_disk)"; }
		run grep -q '"tries"' /var/lib/.widget-updating/settling.json && fail "a try was counted"
		grep -q 'another program is changing packages: process [0-9]* ' <<<"$log" || { echo "$log" >&2 && fail "nobody was told why the $verb waits"; }
		status=$(run cat /var/lib/widget/update-status.json)
		[[ $status == *unsettled*"another program is changing packages: process "* ]] || fail "the status does not say why the $verb waits: $status"
		if [[ $answer == nothing ]]; then
			[[ $status == *"it stays so until then"* ]] || fail "the status does not say why the service is stopped: $status"
		fi
	fi
	if [[ "$verb $point $when" == "update replaced before"* ]]; then
		# An administrator can start it all the same.
		run systemctl start widget
		[[ $(serving) == 2.0.0 ]] || fail "2.0.0 does not come up by hand"
		sleep 12
		answer=$(answering)
		[[ $answer == 2.0.0 ]] || fail "$answer answers after 2.0.0 was started by hand"
	fi
	run rm /run/hold
	reached '! grep -q unsettled /var/lib/widget/update-status.json && systemctl is-active -q widget' 300 || { settle_lines >&2 && fail "the $verb was not finished afterwards"; }
	check_settled
	[[ $verb == update || $version == 1.0.0 ]] || fail "$version is running after the rollback"
	change=
	echo "ok: $verb, program $point, another program began to change packages $when: $want answered meanwhile, and $version runs without a person"
}
# An update is asked for while another program changes packages. The service is not touched, the
# updater is not started again and again by the request, and the update comes by itself once
# that program has ended.
update_waits() {
	local process status asked
	change="an update that was asked for while packages changed"
	start_host
	can_hold_packages
	run bash -c 'cat >/etc/systemd/system/widget-asked.service <<UNIT
[Service]
Type=oneshot
ExecStart=/usr/bin/widget scheduled
UNIT
cat >/etc/systemd/system/widget-asked.path <<UNIT
[Path]
PathChanged=/var/lib/widget/update-request.json
UNIT
systemctl daemon-reload && systemctl start widget-asked.path'
	repeat_settle
	latest v2.0.0
	process=$(run systemctl show widget -p MainPID --value)
	run hold-packages
	run /usr/bin/widget ask
	reached 'grep -q packages_busy /var/lib/widget/update-status.json' || { run journalctl -q --no-pager -o cat -u widget-asked >&2 && fail "the status does not say that the update waits"; }
	sleep 20
	run bash -c '[ -e /run/hold ] && systemctl is-active -q hold-packages' || fail "the other program has ended"
	status=$(run cat /var/lib/widget/update-status.json)
	[[ $status == *"another program is changing packages: process "* ]] || fail "the status does not say why the update waits: $status"
	[[ $(run systemctl show widget -p MainPID --value) == "$process" && $(answering) == 1.0.0 ]] || fail "the service was touched"
	asked=$(run bash -c 'journalctl -b --no-pager -o cat _PID=1 | grep -c "^Starting widget-asked.service" || true')
	((asked == 1)) || fail "the request started the updater $asked times"
	run rm /run/hold
	reached 'grep -q "\"installed\"" /var/lib/widget/update-status.json' 300 || { run journalctl -q --no-pager -o cat -u widget-asked >&2 && fail "the update did not come afterwards"; }
	check_settled
	[[ $version == 2.0.0 ]] || fail "$version is running"
	change=
	echo "ok: an update that was asked for while another program changed packages came by itself, and the service ran until then"
}
if [[ ${HOST:-container} != vm ]]; then
	if ours; then
		was_down=0
		for delay in 0.30 1.50 5.00 14.00; do target=3.0.0 && updater_ended update; done
		for delay in 1.20 3.00 5.00; do target=2.0.0 && updater_ended rollback; done
		((was_down > 0)) || fail "the service was never down when the updater was ended"
		echo "$kind: the service was down after $was_down of 7"
	fi
	if ours; then update_waits; fi
	target=2.0.0
	if ours; then packages_busy update unchanged "before the look" 1.0.0; fi
	if ours; then packages_busy update unchanged "after the look" 1.0.0; fi
	if ours; then packages_busy update replaced "before the look" nothing; fi
	if ours; then packages_busy update replaced "after the look" 2.0.0; fi
	# The earlier data go back before the earlier release does.
	if ours; then packages_busy rollback unchanged "before the look" nothing; fi
	if ours; then packages_busy rollback unchanged "after the look" nothing; fi
	if ours; then packages_busy rollback replaced "before the look" nothing; fi
	if ours; then packages_busy rollback replaced "after the look" nothing; fi
fi

# --- the release that cannot run: the steps in docs/update-recovery.md --------
ours || exit 0
target=4.0.0 delay=6
note() { run cat "${1:-/var/lib/widget}/part1/note"; }
start_host
run bash -c 'echo 1 >/var/lib/widget/part1/note; sync'
cut_update
[[ $(note) == 4 ]] || fail "4.0.0 did not change the data"
run /usr/bin/widget update >/dev/null 2>&1 && fail "the program that cannot run settled the update"
steps=$(./scripts/recovery-steps.sh "$([[ $kind == deb ]] && echo 'Debian and Ubuntu' || echo 'Fedora and RHEL')" widget 1.0.0)
# The host's only account is root, and it has no sudo.
run bash -ec "sudo() { \"\$@\"; }; $steps" >"$work/hand.log" 2>&1 || { cat "$work/hand.log" >&2 && fail "the steps failed"; }
check_settled
[[ $version == 1.0.0 ]] || fail "$version is running after the recovery by hand"
before=/var/lib/.widget-update-replaced-data/before
[[ $(note) == 4 && $(note $before) == 1 ]] || fail "the data hold '$(note)' and the copy from before the update '$(note $before)', want 4 and 1"
grep -qF "$before" "$work/hand.log" || { cat "$work/hand.log" >&2 && fail "the updater did not say where the copy is"; }
echo "ok: a release that cannot run was put right by hand"
