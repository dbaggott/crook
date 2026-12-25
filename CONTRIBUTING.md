# Contributing

**You can run CI's checks locally.** From the repo root:

```bash
shellcheck $(find . \( -name '*.sh' -o -name '*.bash' \) -not -path './.git/*')
actionlint                                             # brew install actionlint
go vet ./... && go test ./...                          # the core and setup
(cd surfaces/herdr-mod && node --test 'test/*.test.js') # the Herdr mod
(cd surfaces/web && node --test)                       # the web app
npx --yes bats@1.13.0 tests/                           # the shell scripts
.github/test-release-scripts.sh                        # the release scripts
.github/changelog-check.sh origin/main "$(gh api user --jq .login)"  # the changelog rules
.github/major-check.sh origin/main                     # a major fragment where one is needed
surfaces/android/gradlew -p surfaces/android \
  assembleDebug testDebugUnitTest lintDebug            # the Android app; needs the Android SDK
```

A pull request that changes what users get adds a changelog fragment
([`changelog.d/README.md`](changelog.d/README.md)).

To run a branch beside a crook you use, see
[Trying a branch](docs/development.md#trying-a-branch).
