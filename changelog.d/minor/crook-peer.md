- `crook peer` introduces your machines to each other, once per pair: run
  `crook peer invite` on one and `crook peer add` with what it printed on the
  other. `crook peer ls` lists a machine's peers and `crook peer remove` removes
  one. Each machine's server now has an identity of its own, which the phone
  learns when it registers. Nothing uses the peers yet.
