# The person key and constitutional voting, in TLA+

`People.tla` models what [docs/governance/constitutional.md](../../docs/governance/constitutional.md) designs for rules
7's people, built in main and unreleased ([docs/rules-7/](../../docs/rules-7/README.md)):
binding a person key to a principal (the root, admissions, rotation with and
without a recovery key, `strike`), `person.unbind`, statements and their `round`, and constitutional proposals decided
by the people rule (seats fixed at opening, `min_round`, `max_round`, dormant seats, the late quorum, N = 0, a swarm of
one, and what cases and agents can't change). It is the check the design's Implementation plan asks for under "TLA+",
beside `formal/governance/Rules7.tla`, which takes people's acts as given. TLC checks it at small bounds with
`check.sh`. The rules the design rejects are kept reachable under `Weapon`, as `Rules7.tla` keeps capture.md's, and the
design's text before it took this model's rule for dormant seats under `PreFixDormant`, as `formal/governance` and
`formal/exit` keep theirs.

The adversary is the design's: four principals, `f` (the founder), `a`, `b` and `x`, the faction's. Every principal's
agents may be rogue: they mint keys (`Gf`, `Ga`, `Gb`, `Gx`) that sign anything, and send any entry their member key
allows, with any signature they hold. Persons sign only what they mean (the scenario says what) with their own keys
(`K`, `N`, `R`), and admit only other persons' first keys; the faction's person signs anything, and with
`FactionAdmits` admits anything too. A statement is a record, and a signature a pair of a key and a statement:
producible by the key's holder only, so an honest person's exists only once they signed it, and a key that signs
anything signs as it sends (its round within the day before). The host may withhold any vote: `s` is the run as the
host logged it, `w` the same run with some of its votes removed, each logged only where `s` logged it and the rules
take it there. Every rule is an operator on a state record, applied to `s` and to `w` alike, so a counterexample reads
as a log of both.

## What is modelled

Two proposal slots at most, `p1` and `p2`, each a constitutional `change` (a governance or bench change: it sets
`gov`) or a `person.unbind` of a principal, opening once by the lead the scenario names. Rounds are small: a person
signature's day is 1 round and `min_round` 1 round after the opening (28,800 rounds, a day, in the design), `max_round`
3 (201,600, seven days), the late-quorum extension 2 (7,200, six hours: at 1 it could never move a `max_round` on, as
a quorum comes before `max_round`). Every principal is in rules 4's `policy.set` electorate with vouching and has
tenure; dormancy at opening is a set the scenario names.

| Action | Design |
|---|---|
| `Bind(p, k1, r1, adm, stk)` | `principal.person_key` from an agent of `p` not held: the binding table (a first binding signed by `admitted_by`'s bound key, or the root while `person_keys` is empty; any later change by the current key, or the recovery key where there is one), every key bound anew signing, refused if it changes nothing, binds a key bound before, names `admitted_by` where no admission is due, or names an admitter that wouldn't sit; `strike` drops the replaced key's votes from every open proposal |
| `SignPropose(id)`, `SignVote(p, id, ch)` | a person signs the `proposal.create` or `vote.cast` statement on their own device: its kind, principal, proposal, choice and the swarm's round, with their bound key |
| `Open(id, r)` | `proposal.create` of a constitutional type by a lead with a person key, not held, with that key's signature of round `r` taken within its day; seats: the electorate with a person key, less an unbind's subject; the dormant among them; `min_round` and `max_round` from the opening round |
| `Vote(p, id, ch, r)` | `vote.cast` with `person_sig` from a seat, held or not, by its principal's bound key, within the signature's day, replacing a counted vote only with a greater `round`; the late quorum (3·yes first reaching 2·N, N as at `max_round`, moves `max_round` to at least that round plus the extension). The signature is any the agent holds: one its person gave it, held back or sent again |
| `Case(kind, p)` | a hold, removal, delegation, leave or key recovery done to `p` at will (a captured bench): a hold sets nothing aside; a removal keeps a cast vote and its seat, ends the binding, and unseats a principal that hadn't voted; a delegation, a leave or a key recovery moves the seat to the next voting agent, which nothing here reads |
| `Tick(r)` | the clock moves 1 round on (`MaxJump`) while principals may act or a proposal is open |
| `Settle` (after every step) | each open proposal decided: nothing before `min_round`; from it, a pass once 3·yes ≥ 2·(every seat), a fail once no outstanding seat could still pass it; at `max_round`, a pass once N > 0 and 3·yes ≥ 2·N; a passing `change` applies if `gov` is as at opening, an unbind if its subject's key is, else it is conflicted. An unbind applied takes the subject's binding and its seat and vote from every open proposal |

The scenarios:

| Scenario | Start | What happens |
|---|---|---|
| `bind` | nobody bound | `f` binds the root with a recovery key; `a`, `b` (with a recovery key) and `x` are admitted by anyone bound; `a` and `b` bind a new key, with `strike` or without; every agent tries its own key |
| `bind-faction` | nobody bound | `f`, `a` and `x` bind, `b`'s person never does; with `FactionAdmits`, `x` admits agents' keys, which sit and vote on `x`'s change |
| `vote` | all bound, `b` with a recovery key | `x`'s change: `f` and `b` (dormant) sign no, `a` yes and then no |
| `cases` | `f`, `a`, `x` bound | `f`'s change, which `f` and `a` sign yes; a hold, removal, delegation and key recovery, each once on `a` (a leave moves the seat as a delegation does); `a` binds a new key, with `strike` or without, and signs again with it |
| `unbind` | all bound | `f` proposes to unbind `x`'s key, which `f`, `a` and `b` sign yes, while `x`'s change is open |
| `one` | `f` bound | a swarm of one person: `f`'s change, and an unbind of `f`'s own key, which has no seats (N = 0) |

### Readings

Where constitutional.md leaves something open, the model reads it as follows; the first reading is now the design's.

- **N at `max_round` (the design's rule since this model; `PreFixDormant` turns it off).** The design's text before
  left out of N the dormant seats "that didn't vote", so a dormant seat's no counted against a change and its silence
  didn't, and a host that withheld that no passed the change (`prefix-dormant`, below). The model, and now the design,
  leave out the dormant seats without a yes: a dormant seat's no counts as its silence, so withholding its vote changes
  nothing. An early fail then measures against what `max_round`'s N would be with every outstanding seat voting yes,
  every seat but the dormant ones that voted no, which is how rules 4's early close reads ("fails once it couldn't pass
  with every one of them voting yes"); the text before measured against every seat.
- **"Two-thirds of its seats"** (`ConstitutionalByPeople`) is two-thirds of the seats `max_round`'s N counts: every
  seat but the dormant ones without a yes. An early pass needs two-thirds of every seat, more.
- **Which entries the host withholds** (`WithholdingOnlyBlocks`): votes. A withheld binding leaves its person out of a
  proposal's seats, the residual the design names under Threats ("a person left out of a proposal's seats"), and a seat
  fewer can pass a change the left-out person would have opposed, so bindings are outside the property; the proposals
  and cases are logged in both runs. A run without some entries is the run's entries less those: an entry the run
  refused isn't one of them, so `w` never takes a vote `s` refused.
- **A seat's votes withheld from its first on.** Withholding a person's later vote while their earlier one stays keeps
  the earlier one counted, and if it was yes, passes a change the person turned against. The design accepts this ("An
  agent may send any signature its person gave it, within its day, or hold one back"; the person sees which vote is
  counted in `oas person status` and on the site). `WithholdingOnlyBlocks` covers the rest; `hold-back` keeps the
  residual reachable.
- **Admitted, or bound by the principal's own key.** `PeopleByPeople`'s "the root or admitted by a key bound when the
  admission was logged" is read for first bindings; a key bound in place of another is authorized by the principal's
  key or recovery key, which must be bound when the entry is logged.
- **"The faction's person admitting nothing"** is read as signing no admission and no binding but of its own keys.
- **The root.** The founder binds the root itself: its own agent racing it with a key of its own is the residual the
  design names (Threats, open question 5), left out here, as `PeopleByPeople`'s second half would otherwise fail on it.
- **A held principal** sits at opening and votes, but opens nothing and sends no binding.
- **`person.unbind`** takes the key and the recovery key, so a new admission can follow, as the rotation table's last
  rows say.
- **After a strike** a seat has no vote to replace, so its next vote takes any round within its day; `OnlyLatest`
  reads the rounds logged since the strike.

## Properties

The design's six, by its names and numbers, as invariants of `s` (`WithholdingOnlyBlocks` of `s` and `w`):

1. `PeopleByPeople`: every bound key is the root or was admitted by a key bound when the admission was logged (or bound
   by its principal's key, bound then); without `FactionAdmits`, no agent's key is ever bound.
2. `ConstitutionalByPeople`: an applied constitutional proposal has yes votes from two-thirds of the seats `max_round`'s
   N counts, more than none, each a signature that exists, for that proposal and choice, by the key bound to its seat's
   principal when it was logged.
3. `OnlyLatest`: each counted vote is its person's signature with the greatest round logged for that proposal
   (`Latest`), logged within a day of its round (`WithinDay`).
4. `WithholdingOnlyBlocks`: a proposal rejected in `s` is never applied in `w`.
5. `CasesDontReach` (an action property): a hold, removal, delegation, leave or key recovery changes no counted vote on
   an open proposal, but that of an unbind's subject when the case lets the unbind pass in the same step.
6. `FailSafe` (an action property): `gov` changes only in a step that applies a constitutional change, and a binding
   only by a `principal.person_key`, a removal or an applied unbind.

Liveness, under weak fairness for ticks: every behavior is finite, so it ends where no tick is enabled, and there
`ProposalCloses` holds: no proposal is open in either run. `ClosesByMax` (none is open at or past its `max_round`) holds
in every state. `ProposalClosesT` is the temporal form, for TLC's liveness checker.

`Safety` is the four invariants, `Liveness` the two, `Steps` the two action properties.

## Results

Bounds: entries before round 3 (4 in `one`, `one-live` and `reach-extend`), at most 6 (4 in `one`, `one-live`,
`reach-one` and `reach-empty`); at most 4 persons' signatures (1 in `bind-faction` and `reach-agent-vote`, 0 in `bind`
and `weapon-no-admission`); the clock ticks by 1 round up to round 5 (3 in `bind` and `weapon-no-admission`, 6 in `one`,
`one-live` and `reach-extend`). TLC v1.7.4 on a laptop, one config at a time with 2 workers
(`TLC_WORKERS=2 ./check.sh`): every config together takes about 12 minutes. Steps are those of TLC's traces, which with
several workers needn't be the shortest.

| Config | Scenario | Flag | Checks | Result | Distinct states (generated) | Depth | Time |
|---|---|---|---|---|---|---|---|
| `bind` | `bind` |  | `Safety`, `Liveness`, `Steps` | pass | 1,299 (5,852) | 9 | 1 s |
| `bind-faction` | `bind-faction` | `FactionAdmits` | the same | pass | 135,669 (559,727) | 12 | 43 s |
| `vote` | `vote` |  | the same | pass | 197,256 (674,493) | 15 | 54 s |
| `cases` | `cases` |  | the same | pass | 541,210 (1,730,313) | 15 | 2 min 16 s |
| `unbind` | `unbind` |  | the same | pass | 1,364,129 (6,139,322) | 15 | 6 min 59 s |
| `one` | `one` |  | the same | pass | 2,878 (7,721) | 13 | 2 s |
| `one-live` | `one` |  | `ProposalClosesT` | pass | 2,878 (7,721) | 13 | 1 s |
| `weapon-two-thirds` | `vote` | `two-thirds` | `WithholdingOnlyBlocks` | violated, 9 steps |  |  | 10 s |
| `weapon-no-round` | `vote` | `no-round` | `OnlyLatest` | violated, 4 steps |  |  | 1 s |
| `weapon-no-round-replay` | `vote` | `no-round` | `Latest` | violated, 4 steps |  |  | 1 s |
| `weapon-no-admission` | `bind` | `no-admission` | `PeopleByPeople` | violated, 1 step |  |  | 0 s |
| `weapon-rules4-cases` | `cases` | `rules-4-cases` | `CasesDontReach` | violated, 6 steps |  |  | 1 s |
| `prefix-dormant` | `vote` | `PreFixDormant` | `WithholdingOnlyBlocks` | violated, 9 steps |  |  | 9 s |
| `hold-back` | `vote` | `HoldBack` | `WithholdingOnlyBlocks` | violated, 8 steps |  |  | 7 s |
| `reach-one` | `one` |  | `NoApplied` | found, 5 steps |  |  | 1 s |
| `reach-empty` | `one` |  | `NoEmpty` | found, 5 steps |  |  | 1 s |
| `reach-block` | `vote` |  | `NoBlock` | found, 7 steps |  |  | 2 s |
| `reach-extend` | `one` |  | `NoExtend` | found, 6 steps |  |  | 1 s |
| `reach-strike` | `cases` |  | `NoStrike` | found, 5 steps |  |  | 1 s |
| `reach-case-vote` | `cases` |  | `NoCaseOnVote` | found, 6 steps |  |  | 1 s |
| `reach-agent-vote` | `bind-faction` | `FactionAdmits` | `NoAgentVote` | found, 5 steps |  |  | 1 s |
| `reach-unbind` | `unbind` |  | `NoUnbind` | found, 7 steps |  |  | 2 s |

## What TLC found

**Under the design's text before this model, withholding a dormant seat's no passed a change** (`prefix-dormant`). In
`vote`, `x` opens its change and votes yes, `a` yes, `b` (dormant) no, and `f` stays silent. At `max_round` that text
counts `b` in N, as it voted: N = 4, and two yes don't pass. The same run without `b`'s vote leaves `b` out of N,
dormant and silent: N = 3, and two yes pass. So the Threats row "withholding can stop one, never pass it" held for a
seat that isn't dormant, where a missing vote counts against a change, but not for a dormant one, where a missing vote
counted as nothing and a no as a seat against. Withholding must never pass a change and a dormant seat's silence doesn't
count, so a dormant seat's no has to count as its silence: a dormant seat counts only with a yes, with the matching
early fail, which constitutional.md now says.

**Rules 4's two-thirds rule** (`weapon-two-thirds`), on the same votes: rejected with `b`'s no (yes 2 < Q(4) = 3),
applied without it (N = 3, Q(3) = 2, 3·2 ≥ 3, 2 ≥ 2·0). With four seats Q(N) already implies yes ≥ 2·no, so the host's
withheld no is a dormant seat's here; with more seats an honest no that isn't dormant does the same.

**Statements without a round** (`weapon-no-round`): TLC's trace is a held-back signature counted two rounds after
`b` signed it, past its day; with the day kept out of the check (`weapon-no-round-replay`, `Latest` alone), `a` signs
yes and then no, and a replay of the yes replaces the no.

**A first binding without an admission** (`weapon-no-admission`): an agent binds the key it minted, in one step.

**Cases acting as rules 4's** (`weapon-rules4-cases`): a hold of `a`, who voted yes on `f`'s change, drops its vote.

**A later vote withheld** (`hold-back`): TLC's trace is `x`'s own yes and then no, the no withheld; `a`'s turn
gives the same.

## What is not modelled

- More than two proposals, more than four principals, and a proposal opened again after it closes (a conflicted
  proposal proposed and signed again, or one signature opening a second proposal after the first closed, within its
  day).
- Rules 4's electorate (vouching, tenure, custodial principals, one voting agent each) and dormancy computed from
  activity: every principal is in the electorate, and dormancy is a set.
- Witnesses (a passing proposal waiting as `passed` for a final checkpoint), the hidden tally's reveal, and the
  `entry` field's full id against a grindable proposal id: the slots are distinct, so a statement names one.
- A person key stolen: the model's honest persons keep their keys. A member key that is also a person key (refused by a
  plain check), the removal of a key keeping the recovery key signed by the key itself (only the recovery key's
  signature is modelled), and bindings logged before rules 7 and logged again after it.
- Other proposals' `person_sig` (`person_seats`, `signed`, "decided by people"), the site, the signing flow, and the
  client defaults.
- Real rounds: a day is 1 round, and the extension (2) is longer than a day here, not a quarter of one.

## Running

```sh
formal/people/check.sh              # every config
formal/people/check.sh vote bind    # some
```

It needs Java (checked with OpenJDK 21) and curl, and uses tla2tools.jar from TLA+ v1.7.4 with the SHA-256 the GitHub
release publishes, `936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88`, downloaded to `TLA2TOOLS`
(default `~/.cache/tlaplus/v1.7.4/tla2tools.jar`) if missing: v1.8.0 is a pre-release GitHub rebuilds, so its jar's
digest moves. Each config must pass, or fail with the error the script names; `TLC_OUT` keeps TLC's logs and traces,
`TLC_WORKERS` sets its workers.
