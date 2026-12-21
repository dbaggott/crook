#!/usr/bin/env bats
#
# Tests for the curl installer, install.sh, against a fake release: curl
# serves the files under $REL/<tag>/ for the release's download URLs and
# answers releases/latest with $REL/latest's tag, uname reports $UNAME_S and
# $UNAME_M, and gh verifies provenance as $D/gh says: "pass", "fail" or
# "absent", which leaves it off PATH. Each archive's crook prints its version,
# OS and architecture, so a test can tell which one was installed.

SRC="${BATS_TEST_DIRNAME}/.."

bats_require_minimum_version 1.5.0

setup() {
  T=$(cd "$BATS_TEST_TMPDIR" && pwd -P)
  export D="$T/data" REL="$T/releases" HOME="$T/home"
  mkdir -p "$D" "$REL" "$HOME"
  export UNAME_S=Darwin UNAME_M=arm64
  echo pass >"$D/gh"

  # Only what install.sh runs, so that a gh elsewhere on PATH can't answer.
  STUB="$T/stub"; mkdir -p "$STUB"
  local tool
  for tool in awk cat chmod grep gzip head install mkdir mktemp rm sh shasum sha256sum tar; do
    if command -v "$tool" >/dev/null; then ln -s "$(command -v "$tool")" "$STUB/$tool"; fi
  done

  cat >"$STUB/curl" <<'SH'
#!/bin/sh
out= format= url=
while [ $# -gt 0 ]; do
  case $1 in
  -o) out=$2; shift ;;
  -w) format=$2; shift ;;
  -*) ;;
  *) url=$1 ;;
  esac
  shift
done
echo "$url" >>"$D/curl"
case $url in
https://github.com/dbaggott/crook/releases/latest)
  [ "$format" = '%{url_effective}' ] || exit 2
  printf 'https://github.com/dbaggott/crook/releases/tag/%s' "$(cat "$REL/latest")" ;;
https://github.com/dbaggott/crook/releases/download/*)
  file=$REL/${url#https://github.com/dbaggott/crook/releases/download/}
  [ -f "$file" ] || exit 22
  cat "$file" >"$out" ;;
*) exit 6 ;;
esac
SH
  cat >"$STUB/uname" <<'SH'
#!/bin/sh
case $1 in -s) echo "$UNAME_S" ;; -m) echo "$UNAME_M" ;; esac
SH
  cat >"$STUB/gh" <<'SH'
#!/bin/sh
case "$1 $2" in
"attestation verify")
  case $3 in --help) echo "  --source-ref string" ;; *) echo "$*" >>"$D/gh-verify"; [ "$(cat "$D/gh")" = pass ] ;; esac ;;
"auth token") echo token ;;
*) exit 1 ;;
esac
SH
  chmod +x "$STUB"/curl "$STUB"/uname "$STUB"/gh

  make_release v1.2.3
  echo v1.2.3 >"$REL/latest"
}

# <tag>: a release of crook archives for every OS and architecture, with its
# checksums.txt.
make_release() {
  local dir="$REL/$1" os arch
  mkdir -p "$dir"
  for os in darwin linux; do
    for arch in amd64 arm64; do
      mkdir -p "$T/build/$1/${os}_$arch"
      printf '#!/bin/sh\necho %s/%s/%s\n' "${1#v}" "$os" "$arch" >"$T/build/$1/${os}_$arch/crook"
      chmod +x "$T/build/$1/${os}_$arch/crook"
      tar -czf "$dir/crook_${os}_$arch.tar.gz" -C "$T/build/$1/${os}_$arch" crook
    done
  done
  (cd "$dir" && for f in *.tar.gz; do printf '%s  %s\n' "$(sha "$f")" "$f"; done >checksums.txt)
}

sha() {
  if command -v sha256sum >/dev/null; then sha256sum "$1" | awk '{print $1}'; else shasum -a 256 "$1" | awk '{print $1}'; fi
}

# Runs install.sh into $T/prefix with the stubs alone on PATH, plus "$@" as
# environment assignments.
install_crook() {
  [ "$(cat "$D/gh")" != absent ] || rm -f "$STUB/gh"
  run /usr/bin/env PATH="$STUB" PREFIX="$T/prefix" "$@" sh "$SRC/install.sh"
}

@test "it installs the archive for each OS and architecture" {
  local s m want
  for s in Darwin Linux; do
    for m in arm64 aarch64 x86_64 amd64; do
      case $m in arm64 | aarch64) want=arm64 ;; *) want=amd64 ;; esac
      rm -rf "$T/prefix"
      install_crook UNAME_S=$s UNAME_M=$m
      [ "$status" -eq 0 ]
      local os; os=$(echo "$s" | tr '[:upper:]' '[:lower:]')
      [ "$("$T/prefix/bin/crook")" = "1.2.3/$os/$want" ]
      [[ "$output" == *"Verified build provenance for crook_${os}_$want.tar.gz (v1.2.3)."* ]]
    done
  done
}

@test "the latest release is resolved once, and the archive and checksums come from it" {
  install_crook
  [ "$status" -eq 0 ]
  [ "$(cat "$D/curl")" = "https://github.com/dbaggott/crook/releases/latest
https://github.com/dbaggott/crook/releases/download/v1.2.3/crook_darwin_arm64.tar.gz
https://github.com/dbaggott/crook/releases/download/v1.2.3/checksums.txt" ]
  [[ "$output" == *"Installed crook 1.2.3/darwin/arm64 to $T/prefix/bin/crook"* ]]
}

@test "CROOK_VERSION picks the release, with or without its v" {
  make_release v1.0.0
  install_crook CROOK_VERSION=1.0.0
  [ "$status" -eq 0 ]
  [ "$("$T/prefix/bin/crook")" = 1.0.0/darwin/arm64 ]
  install_crook CROOK_VERSION=v1.2.3
  [ "$status" -eq 0 ]
  [ "$("$T/prefix/bin/crook")" = 1.2.3/darwin/arm64 ]
}

@test "provenance is verified against the release workflow on main" {
  install_crook
  [ "$status" -eq 0 ]
  [[ "$(cat "$D/gh-verify")" == *"--repo dbaggott/crook --signer-workflow dbaggott/crook/.github/workflows/release.yml --source-ref refs/heads/main" ]]
}

@test "a checksum mismatch installs nothing" {
  echo tampered >>"$REL/v1.2.3/crook_darwin_arm64.tar.gz"
  install_crook
  [ "$status" -eq 1 ]
  [[ "$output" == *"checksum mismatch for crook_darwin_arm64.tar.gz"* ]]
  [ ! -e "$T/prefix/bin/crook" ]
}

@test "an archive missing from checksums.txt installs nothing" {
  grep -v darwin_arm64 "$REL/v1.2.3/checksums.txt" >"$T/sums" && mv "$T/sums" "$REL/v1.2.3/checksums.txt"
  install_crook
  [ "$status" -eq 1 ]
  [[ "$output" == *"crook_darwin_arm64.tar.gz is not listed in checksums.txt"* ]]
  [ ! -e "$T/prefix/bin/crook" ]
}

@test "a release that doesn't exist installs nothing" {
  install_crook CROOK_VERSION=9.9.9
  [ "$status" -eq 1 ]
  [[ "$output" == *"does release 'v9.9.9' exist?"* ]]
  [ ! -e "$T/prefix/bin/crook" ]
}

@test "failed provenance installs nothing" {
  echo fail >"$D/gh"
  install_crook
  [ "$status" -eq 1 ]
  [[ "$output" == *"provenance verification failed for crook_darwin_arm64.tar.gz (v1.2.3)"* ]]
  [ ! -e "$T/prefix/bin/crook" ]
}

@test "without gh it installs, saying provenance was not verified" {
  echo absent >"$D/gh"
  install_crook
  [ "$status" -eq 0 ]
  [[ "$output" == *"Provenance not verified: gh is not installed"* ]]
  [ -x "$T/prefix/bin/crook" ]
}

@test "an OS without releases installs nothing" {
  install_crook UNAME_S=FreeBSD
  [ "$status" -eq 1 ]
  [[ "$output" == *"unsupported OS: FreeBSD"* ]]
}

@test "a first install says to put the folder on PATH, and to run crook setup" {
  install_crook SHELL=/bin/zsh
  [ "$status" -eq 0 ]
  [[ "$output" == *"Add $T/prefix/bin to your PATH, in $HOME/.zprofile:"* ]]
  [[ "$output" == *"To finish installing, run:"*"crook setup"* ]]
}

@test "a folder already on PATH is not named again" {
  run /usr/bin/env PATH="$T/prefix/bin:$STUB" PREFIX="$T/prefix" sh "$SRC/install.sh"
  [ "$status" -eq 0 ]
  [[ "$output" != *"to your PATH"* ]]
  [[ "$output" == *"To finish installing, run:"*"crook setup"* ]]
}

@test "installing over a copy replaces it, and still says to run crook setup" {
  make_release v1.0.0
  install_crook CROOK_VERSION=v1.0.0
  install_crook
  [ "$status" -eq 0 ]
  [[ "$output" == *"Replaced crook 1.0.0/darwin/arm64 with 1.2.3/darwin/arm64 at $T/prefix/bin/crook"* ]]
  [[ "$output" == *"To finish installing, run:"*"crook setup"* ]]
}
