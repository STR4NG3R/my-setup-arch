#!/usr/bin/env bash
# Verifies against archlinux.org that every name in packages/**/*.packages is a
# package or a package group of the official repos (core, extra, multilib).
# Needs network. Run before releasing: `make check-packages`.
set -euo pipefail
cd "$(dirname "$(readlink -f "$0")")/.."

official() { # succeeds if $1 is an official package or group
  local repos
  repos=$(curl -fsS --max-time 30 "https://archlinux.org/packages/search/json/?name=$1" |
    python3 -c 'import sys,json; print(" ".join(sorted({r["repo"] for r in json.load(sys.stdin)["results"]})))')
  [[ -n $repos ]] && return 0
  [[ $(curl -s -o /dev/null -w '%{http_code}' --max-time 30 "https://archlinux.org/groups/x86_64/$1/") == 200 ]]
}

fail=0
while IFS= read -r f; do
  for p in $(sed 's/#.*//' "$f"); do
    official "$p" || { echo "${f#packages/}: $p is NOT in the official repos"; fail=1; }
    sleep 0.3
  done
done < <(find packages -name '*.packages' | sort)
exit $fail
