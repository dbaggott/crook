Both ports are approved; the opencode one still needs its question check.

**Your move:**
- Merge PR 213 (the shepherd is watching for the merge):
  ```
  gh pr merge 213 --repo dbaggott/dnbg-plugins --squash --auto
  ```
- Tell me what you'd like to clarify about the opencode question check for PR 215, or report how it went.
- Run the Codex Q1 trial for https://github.com/dbaggott/dnbg-plugins/issues/201.
- Free up disk space, and stop the opencode service if it isn't yours:

```
opencode service stop
```

Then I'll dispatch the three port issues.
