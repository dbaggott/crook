#!/usr/bin/env bats
#
# Tests for .github/apk-version-code.sh, the Android versionCode of a release
# version.

SRC="${BATS_TEST_DIRNAME}/.."

bats_require_minimum_version 1.5.0

code() { run "$SRC/.github/apk-version-code.sh" "$@"; }

@test "1.0.0 is 10000, above every crook-android-v<n> release's run number" {
  code 1.0.0
  [ "$status" -eq 0 ]
  [ "$output" = 10000 ]
}

@test "each part has its own two digits" {
  code 1.2.3
  [ "$output" = 10203 ]
  code 12.34.56
  [ "$output" = 123456 ]
  code 99.99.99
  [ "$output" = 999999 ]
  code 0.0.1
  [ "$output" = 1 ]
}

@test "every next version, by patch, minor or major, has a higher code" {
  local v next prev
  for v in 1.0.0 1.0.98 1.1.0 1.98.98 2.0.0 98.98.98; do
    IFS=. read -r x y z <<<"$v"
    code "$v"; prev=$output
    for next in "$x.$y.$((z + 1))" "$x.$((y + 1)).0" "$((x + 1)).0.0"; do
      code "$next"
      [ "$status" -eq 0 ]
      [ "$output" -gt "$prev" ]
    done
  done
}

@test "a part of 100 or more, or a version that is not X.Y.Z, is refused" {
  local bad
  for bad in 1.100.0 100.0.0 1.0.100 1.0 1.0.0.0 v1.0.0 1.01.0 dev ""; do
    code "$bad"
    [ "$status" -eq 1 ]
    [[ "$output" == *"is not <major>.<minor>.<patch>"* ]]
  done
}
