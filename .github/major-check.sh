#!/usr/bin/env bash
# Fails a pull request that changes one of the numbers below without adding,
# moving or editing a fragment in changelog.d/major (changelog.d/README.md),
# printing each change to stderr. Exits 1 too when a number is no longer
# where the list says, so the list can't go stale unnoticed.
#
# Given no arguments, a GitHub Actions run of a pull_request event takes the
# base from the run, origin/$GITHUB_BASE_REF, which needs the checkout's
# fetch-depth: 0. Anywhere else, as on a push, no arguments check nothing.
#
# Usage: .github/major-check.sh [<base>]
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

# The numbers that two things the user runs must agree on, so that changing
# one breaks a mixed setup and is a major release: docs/development.md's "Versions",
# from D2 of https://github.com/dbaggott/crook/issues/28, decides what belongs
# here. Each entry is a file and an extended regular expression that finds the
# number in it, ending in the number: the check compares only that number, so
# the rest of the text the pattern matches can change freely.
numbers=(
  'core/inbox/types.go|const ProtocolVersion = [0-9]+'
  'core/inbox/types.go|const ReportVersion = [0-9]+'
  'protocol/report.schema.json|"version": \{[^}]*"const": [0-9]+'
  'core/serve/serve.go|"[A-Z]+ /v[0-9]+'
)

if (($# == 0)) && [[ ${GITHUB_ACTIONS:-} == true && ${GITHUB_EVENT_NAME:-} == pull_request ]]; then
  set -- "origin/${GITHUB_BASE_REF:?a pull_request run has GITHUB_BASE_REF}"
fi
if (($# == 0)); then
  echo "major-check.sh: no base, so no pull request to check"
  exit 0
fi
base=$1
branched=$(git merge-base "$base" HEAD)

# Takes a commit, a file and a pattern, and prints the numbers its matches in
# the file there end in, one per line, or nothing when the file is not there.
matches() {
  git show "$1:$2" 2>/dev/null | grep -oE -- "$3" | grep -oE '[0-9]+$' | sort -u || true
}

failed=0 changed=()
for entry in "${numbers[@]}"; do
  file=${entry%%|*} pattern=${entry#*|}
  now=$(matches HEAD "$file" "$pattern")
  if [[ -z $now ]]; then
    echo "major-check.sh: $file has no '$pattern'; point its entry at where the number is now" >&2
    failed=1
    continue
  fi
  before=$(matches "$branched" "$file" "$pattern")
  if [[ $before != "$now" ]]; then
    changed+=("$file, '$pattern': ${before//$'\n'/, } -> ${now//$'\n'/, }")
  fi
done

if ((${#changed[@]})) && [[ -z $(git diff --name-only --diff-filter=AMR "$base"...HEAD -- changelog.d/major) ]]; then
  echo "These change what a mixed setup needs to agree on, so add a changelog fragment in changelog.d/major (changelog.d/README.md):" >&2
  printf '  %s\n' "${changed[@]}" >&2
  failed=1
fi
if ((failed)); then
  exit 1
fi
if ((${#changed[@]})); then
  echo "ok: a major release, for ${#changed[@]} changed number(s)"
else
  echo "ok: no number a mixed setup needs to agree on changed"
fi
