- `crook setup` asks whether to set up the server for your phone, as it asks
  about the hooks, and remembers the answer. `crook setup --phone` sets it up
  without asking, in place of `--serve`, which still works, and the new
  `crook setup --no-phone` stops the server and removes it.
- `crook status` shows what is set up on a machine, and whether it works: the
  Herdr mod, the hooks, and the phone's server. `crook setup` ends by printing it.
- `crook --help` and `crook setup --help` say what each command and flag does.
