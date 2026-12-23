#!/usr/bin/env bats
#
# Tests for .github/major-check.sh on fixture pull requests: a throwaway repo
# whose main holds this checkout's copies of the files the check reads, and a
# branch off it that changes them.

SRC="${BATS_TEST_DIRNAME}/.."

bats_require_minimum_version 1.5.0

setup() {
  R="$BATS_TEST_TMPDIR/repo"
  local f
  for f in .github/major-check.sh core/inbox/types.go protocol/report.schema.json core/serve/serve.go; do
    mkdir -p "$R/$(dirname "$f")"
    cp "$SRC/$f" "$R/$f"
  done
  git -C "$R" init -q -b main
  commit "Start"
  git -C "$R" checkout -q -b pr
  unset GITHUB_ACTIONS GITHUB_EVENT_NAME GITHUB_BASE_REF
}

commit() {
  git -C "$R" add -A
  git -C "$R" -c user.name=t -c user.email=t@t commit -q -m "$1"
}

# <file> <sed expression>: edits the file in place, and checks that it changed.
edit() {
  sed -E "$2" "$R/$1" >"$R/$1.new"
  ! cmp -s "$R/$1" "$R/$1.new"
  mv "$R/$1.new" "$R/$1"
}

# <level>: adds a changelog fragment at that level.
fragment() {
  mkdir -p "$R/changelog.d/$1"
  echo "- A change." >"$R/changelog.d/$1/change.md"
}

check() { cd "$R" && run .github/major-check.sh main; }

@test "a pull request that changes none of the numbers passes" {
  echo "// another line" >>"$R/core/serve/serve.go"
  commit "Not a number"
  check
  [ "$status" -eq 0 ]
  [[ "$output" == *"ok: no number"* ]]
}

@test "changing ProtocolVersion fails without a major fragment, and passes with one" {
  edit core/inbox/types.go 's/^(const ProtocolVersion = )[0-9]+/\199/'
  commit "Protocol"
  check
  [ "$status" -eq 1 ]
  [[ "$output" == *"core/inbox/types.go, 'const ProtocolVersion = [0-9]+': "*" -> 99"* ]]
  fragment major
  commit "Major"
  check
  [ "$status" -eq 0 ]
}

@test "changing the report contract's version in the core or the schema fails without a major fragment" {
  edit core/inbox/types.go 's/^(const ReportVersion = )[0-9]+/\199/'
  commit "Report version in the core"
  check
  [ "$status" -eq 1 ]
  [[ "$output" == *"'const ReportVersion = [0-9]+': "*" -> 99"* ]]

  git -C "$R" reset -q --hard main
  edit protocol/report.schema.json 's/("version": \{[^}]*"const": )[0-9]+/\199/'
  commit "Report version in the schema"
  check
  [ "$status" -eq 1 ]
  [[ "$output" == *"protocol/report.schema.json, "*" -> 99"* ]]
}

@test "editing the text around the report contract's version, but not the number, passes" {
  edit protocol/report.schema.json 's/("version": \{ "description": ")[^"]*/\1Edited 42 times./'
  commit "Version's description"
  check
  [ "$status" -eq 0 ]
  [[ "$output" == *"ok: no number"* ]]
}

@test "changing the server's /vN path fails without a major fragment" {
  edit core/serve/serve.go 's#"([A-Z]+) /v[0-9]+/#"\1 /v99/#g'
  commit "Path"
  check
  [ "$status" -eq 1 ]
  [[ "$output" == *"core/serve/serve.go, "*" -> 99"* ]]
}

@test "a route with another method on the same /vN passes without a fragment" {
  edit core/serve/serve.go 's#"GET (/v[0-9]+/cards)"#"DELETE \1"#'
  commit "Another method"
  check
  [ "$status" -eq 0 ]
  [[ "$output" == *"ok: no number"* ]]
}

@test "a fragment at another level does not stand for a major one" {
  edit core/inbox/types.go 's/^(const ProtocolVersion = )[0-9]+/\199/'
  fragment minor
  commit "Protocol, as minor"
  check
  [ "$status" -eq 1 ]
}

@test "a number no longer where the list says fails, even unchanged elsewhere" {
  edit core/inbox/types.go 's/^const ProtocolVersion = /const WireVersion = /'
  commit "Renamed"
  check
  [ "$status" -eq 1 ]
  [[ "$output" == *"core/inbox/types.go has no 'const ProtocolVersion = [0-9]+'"* ]]
}

@test "with no base, outside a pull request run, it checks nothing" {
  edit core/inbox/types.go 's/^(const ProtocolVersion = )[0-9]+/\199/'
  commit "Protocol"
  cd "$R" && run .github/major-check.sh
  [ "$status" -eq 0 ]
  [[ "$output" == *"no base"* ]]
}
