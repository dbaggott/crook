#!/usr/bin/env bash
# Installs crook from a checkout of this repo, for development: builds the core
# into a folder on the login shell's PATH and runs its `crook setup --dev`,
# which links the checkout's mod into Herdr live, rather than the copy the
# build carries. Run it again after pulling.
#
# By default it installs from the repo's main checkout, even when run from a
# linked worktree, so that removing a worktree does not leave Herdr's mod link
# pointing at nothing. --here installs from the checkout this script is in,
# still in place of the crook in use; try.sh tries a branch beside it. --layout
# and --phone are passed to `crook setup`, and --phone sets up the server for a
# phone.
#
#   scripts/dev-install.sh [--here] [--phone] [--layout <name>]
#
# CROOK_BIN names the folder for the core, ~/.local/bin by default (not
# GOBIN, which version managers set to a folder of their own).
# Exits as `crook setup` does: 0 when every step is done, 1 when one is left
# (each says what to do), 2 on a usage error; and 3 when the core could not be
# installed, so setup did not run.
set -euo pipefail

usage() { echo "usage: dev-install.sh [--here] [--phone] [--layout <name>]" >&2; exit 2; }

here=$(cd "$(dirname "$0")/.." && pwd)
from_main=true
setup_args=()
while [ $# -gt 0 ]; do
  case $1 in
    --here) from_main=false ;;
    --phone) setup_args+=(--phone) ;;
    --layout) [ $# -ge 2 ] || usage; setup_args+=(--layout "$2"); shift ;;
    *) usage ;;
  esac
  shift
done

src=$here
if $from_main; then
  # The first entry of git worktree list is the main checkout, or the bare
  # repository when there is none.
  main=$(git -C "$here" worktree list --porcelain 2>/dev/null | sed -n '1s/^worktree //p')
  if [ -n "$main" ] && [ -f "$main/go.mod" ]; then
    src=$main
  else
    echo "dev-install.sh: found no main checkout with go.mod; pull it, or run with --here to install from $here" >&2
    exit 3
  fi
fi

bin=${CROOK_BIN:-$HOME/.local/bin}
command -v go >/dev/null || { echo "dev-install.sh: go is not on PATH" >&2; exit 3; }
mkdir -p "$bin" && (cd "$src" && GOBIN="$bin" go install ./core/cmd/crook) || exit 3
echo "dev-install.sh: installed $bin/crook from $src"
exec "$bin/crook" setup --dev "$src" ${setup_args[@]+"${setup_args[@]}"}
