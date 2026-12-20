# Contributing

**You can run CI's checks locally.** From the repo root:

```bash
shellcheck $(find . \( -name '*.sh' -o -name '*.bash' \) -not -path './.git/*')
actionlint                                             # brew install actionlint
go vet ./... && go test ./...                          # the core and setup
(cd surfaces/herdr-mod && node --test test/inbox.test.js)   # the Herdr mod
npx --yes bats@1.13.0 tests/                           # the shell scripts
surfaces/android/gradlew -p surfaces/android \
  assembleDebug testDebugUnitTest lintDebug            # the Android app; needs the Android SDK
```

`TestDnbgTurnEndLabels` and `TestDnbgPromptLabel` skip here. To run them, set
`DNBG_WRITER_FIXTURES` to `tests/fixtures` of a dnbg-plugins checkout.
