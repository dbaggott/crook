#!/usr/bin/env bats
#
# Tests for scripts/dev-install.sh. Each test copies it into a throwaway repo
# whose main checkout is $R/main, and runs it with go stubbed: the crook it
# installs records each call in $D/crook, and exits with the number in
# $D/setup-exit, if any. What `crook setup` does is the core's own tests'.

SRC="${BATS_TEST_DIRNAME}/.."

bats_require_minimum_version 1.5.0

setup() {
  # Resolved, as git worktree list prints it (/var is a link on macOS).
  T=$(cd "$BATS_TEST_TMPDIR" && pwd -P)
  export D="$T/data" HOME="$T/home"; mkdir -p "$D" "$HOME"
  export CROOK_BIN="$T/bin"
  unset GOBIN

  STUB="$T/stub"; mkdir -p "$STUB"
  cat > "$STUB/go" <<'SH'
#!/usr/bin/env bash
echo "$PWD $*" >> "$D/go"
cat > "$GOBIN/crook" <<'CROOK'
#!/usr/bin/env bash
echo "$*" >> "$D/crook"
exit "$(cat "$D/setup-exit" 2>/dev/null || echo 0)"
CROOK
chmod +x "$GOBIN/crook"
SH
  chmod +x "$STUB"/*
  # Only the tools the script uses.
  ln -s "$(command -v git)" "$STUB/git"
  export PATH="$STUB:/usr/bin:/bin"

  R="$T/repo"
  make_repo "$R/main"
}

# <dir>: a git repo holding dev-install.sh.
make_repo() {
  mkdir -p "$1/scripts"
  cp "$SRC/scripts/dev-install.sh" "$1/scripts/"
  touch "$1/go.mod"
  git -C "$1" init -q -b main
  git -C "$1" add -A
  git -C "$1" -c user.name=t -c user.email=t@t commit -q -m init
}

@test "a bad flag is a usage error" {
  run "$R/main/scripts/dev-install.sh" --bogus
  [ "$status" -eq 2 ]
  [[ "$output" == *"usage: dev-install.sh"* ]]
}

@test "from a worktree it installs the main checkout's core and links its mod" {
  git -C "$R/main" worktree add -q "$R/wt" -b wt
  run "$R/wt/scripts/dev-install.sh"
  [ "$status" -eq 0 ]
  grep -q "^$R/main install ./core/cmd/crook$" "$D/go"
  [ "$(cat "$D/crook")" = "setup --dev $R/main" ]
}

@test "--here installs the worktree's, and --layout reaches setup" {
  git -C "$R/main" worktree add -q "$R/wt" -b wt
  run "$R/wt/scripts/dev-install.sh" --here --layout mine
  [ "$status" -eq 0 ]
  grep -q "^$R/wt install" "$D/go"
  [ "$(cat "$D/crook")" = "setup --dev $R/wt --layout mine" ]
}

@test "worktrees of a bare repo need --here" {
  git clone -q --bare "$R/main" "$R/bare.git"
  git -C "$R/bare.git" worktree add -q "$R/bwt" main
  run "$R/bwt/scripts/dev-install.sh"
  [ "$status" -eq 3 ]
  [[ "$output" == *"run with --here"* ]]
  [ ! -e "$D/crook" ]
  run "$R/bwt/scripts/dev-install.sh" --here
  [ "$status" -eq 0 ]
  [ "$(cat "$D/crook")" = "setup --dev $R/bwt" ]
}

@test "a step setup leaves is the exit code" {
  echo 1 > "$D/setup-exit"
  run "$R/main/scripts/dev-install.sh"
  [ "$status" -eq 1 ]
}

@test "--phone reaches setup" {
  run "$R/main/scripts/dev-install.sh" --phone --layout mine
  [ "$status" -eq 0 ]
  [ "$(cat "$D/crook")" = "setup --dev $R/main --phone --layout mine" ]
}
