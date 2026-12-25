#!/usr/bin/env bash
# Runs a command with this checkout's crook in place of the installed one, and
# with cards and a Herdr of its own, so that the cards and agents of the crook
# in use stay as they are. "Trying a branch" in docs/development.md says how to
# use it, and what it does not cover.
#
#   scripts/try.sh crook|hc [<argument>...]
#   scripts/try.sh <command> [<argument>...]
#   scripts/try.sh --outside <command>|hc [<argument>...]
#   scripts/try.sh --stop
#
# crook and hc run here. Any other command starts in a terminal of the trial's
# Herdr, and the call comes back at once: an agent reports its status to the
# terminal it is in, which may be one of the Herdr in use. With --outside the
# agent is in no Herdr as far as the trial's crook can tell: its terminal is in
# a second one, which --outside hc reaches. --stop ends both with all that runs
# in them, and removes the trial's files. Each checkout has one trial, which
# lasts from call to call.
# Exits as the command does, 2 on a usage error or a refused command, and 3 when the build failed.
set -euo pipefail

usage() { echo "usage: try.sh [--outside] <command> [<argument>...] | try.sh --stop" >&2; exit 2; }

outside=false
case ${1-} in
  --outside) outside=true; shift; case ${1-} in crook | -*) usage ;; esac ;;
  --stop) [ $# -eq 1 ] || usage ;;
  -*) usage ;;
esac
[ $# -gt 0 ] || usage

here=$(cd "$(dirname "$0")/.." && pwd -P)
# Herdr puts its socket under XDG_STATE_HOME, and a socket's path may be no
# longer than about 100 characters.
trial=$HOME/.cache/crook-try/$(printf %s "$here" | cksum | cut -d' ' -f1)
screens=$trial/outside

# These show a terminal in this one, and pass on the status its agent reports.
if [ "$1" = hc ] && [ -n "${HC_TERMINAL_ID-}" ]; then
  case ${2-} in
    '' | -* | attach | run)
      echo "try.sh: hc ${2-} would show the trial's agent to the Herdr this terminal is in; use hc read and hc send, or a terminal outside Herdr" >&2
      exit 2 ;;
  esac
fi

# hc finds its Herdr by XDG_STATE_HOME. The HC_ variables are of the terminal
# this runs in.
for v in $(compgen -e HC_ || true); do unset "$v"; done
export XDG_STATE_HOME=$trial

if [ "$1" = --stop ]; then
  for state in "$trial" "$screens"; do
    if [ -d "$state/herdr-core" ]; then XDG_STATE_HOME=$state hc server stop; fi
  done
  rm -rf "$trial"
  exit
fi

mkdir -p "$trial/bin"
(cd "$here" && go build -o "$trial/build/crook" ./core/cmd/crook) || exit 3
cat > "$trial/bin/crook" <<'SHIM'
#!/bin/sh
case ${1-} in
  setup | self-upgrade | serve | peer)
    echo "crook $1 reaches past a trial, to the crook in use or to other machines, so a trial does not run it" >&2
    exit 2 ;;
esac
exec "$(dirname "$0")/../build/crook" "$@"
SHIM
chmod +x "$trial/bin/crook"
export PATH=$trial/bin:$PATH

# Without hc there is no Herdr to keep the command from.
if [ "$1" != crook ] && [ "$1" != hc ] && command -v hc >/dev/null; then
  # Herdr gives a program the login shell's environment, not this one.
  environment=("PATH=$PATH" "XDG_STATE_HOME=$trial")
  if $outside; then environment=(-u HC_TERMINAL_ID -u HC_TERMINAL_SOCKET -u HC_SCOPE "${environment[@]}"); fi
  set -- hc run --bg env "${environment[@]}" "$@"
fi
if $outside; then export XDG_STATE_HOME=$screens; fi
exec "$@"
