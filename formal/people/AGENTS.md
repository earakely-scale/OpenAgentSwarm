# formal/people

A TLA+ model of rules 7's person key and constitutional voting, checked by hand with `check.sh`; no CI job runs it.
[README.md](README.md) says what it models and records every config's result.

| Model | Covers | Change it with |
|---|---|---|
| `People.tla` | [docs/governance/constitutional.md](../../docs/governance/constitutional.md): "The person key" (binding, admission and the root, rotation, `strike`, `person.unbind`), "Statements" (the `round` window, replacement only at a greater round) and "Voting" (seats, the people rule, `min_round`, `max_round`, dormancy, the late quorum, N = 0, what cases and agents can't change), the check its Implementation plan asks for under "TLA+". No code implements it yet: the plan's pieces 5 ("People in the state") and 6 ("Constitutional voting") will, and the model's operators should then follow their functions by name | a change to those sections, and, once pieces 5 and 6 are built, a change to their state code |

Each config either passes or fails with the error `check.sh` records for it. A config that fails on purpose keeps a
counterexample reachable: `weapon-*` configs are rules the design rejects (its "Weapons kept under a flag"),
`prefix-dormant` is the design's text before it took the model's rule for dormant seats (README, "What TLC found"),
`hold-back` is the residual the design accepts, and `reach-*` configs must find the states their passing configs are
about. After changing the model or a config, run its configs and update the README's results table (states, depth, time)
with what TLC printed. Big configs go to a Linux VM, not a laptop.
