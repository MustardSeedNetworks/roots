#!/usr/bin/env bash
# Print the commands docs/update-recovery.md gives for a platform, ready to run,
# so that the tests run what an operator reads.
#
#   scripts/recovery-steps.sh HEADING PRODUCT VERSION
set -euo pipefail
heading=${1:?} product=${2:?} version=${3:?}
steps=$(awk -v heading="**$heading**" '
	index($0, heading) == 1 { found = 1 }
	found && /^```$/ { exit }
	inside { print }
	found && /^```sh$/ { inside = 1 }
' "$(dirname "$0")/../docs/update-recovery.md" | sed -e "s/<product>/$product/g" -e "s/<version>/$version/g")
[[ -n $steps ]] || { echo "docs/update-recovery.md has no steps for $heading" >&2 && exit 1; }
printf '%s\n' "$steps"
