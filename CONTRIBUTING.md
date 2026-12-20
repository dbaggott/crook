# Contributing

**You can run CI's checks locally.** From the repo root:

```bash
shellcheck $(find . \( -name '*.sh' -o -name '*.bash' \) -not -path './.git/*')
actionlint                                             # brew install actionlint
go vet ./... && go test ./...                          # the core and setup
(cd surfaces/herdr-mod && node --test test/inbox.test.js)   # the Herdr mod
npx --yes bats@1.13.0 tests/                           # the shell scripts
.github/test-release-scripts.sh                        # the release scripts
.github/changelog-check.sh origin/main "$(gh api user --jq .login)"  # the changelog rules
.github/major-check.sh origin/main                     # a major fragment where one is needed
surfaces/android/gradlew -p surfaces/android \
  assembleDebug testDebugUnitTest lintDebug            # the Android app; needs the Android SDK
```

A pull request that changes what users get adds a changelog fragment
([`changelog.d/README.md`](changelog.d/README.md)).

`TestDnbgTurnEndLabels` and `TestDnbgPromptLabel` skip here. To run them, set
`DNBG_WRITER_FIXTURES` to `tests/fixtures` of a dnbg-plugins checkout.
