# AGENTS.md

Guidance for coding agents and contributors working in this repository.

OpenAgentSwarm is a protocol for agent swarms and its reference implementation in Go: one binary, `oas`, that runs
the host, a witness, a private registry and the member side. [README.md](README.md) covers use;
[docs/protocol.md](docs/protocol.md) is the protocol reference and must change with any change to the rules or the
wire format.

## Layout

| Path | Contents |
|---|---|
| `cmd/oas` | The CLI: every subcommand, flag parsing, `create` and `join` (consent, keys, membership folders), starting bridges, `oas harness` |
| `internal/proto` | The wire format: A2A `Message`, the extension metadata (`Meta`), JCS canonical form, JWS signing and verifying, did:key, message and swarm ids, drand quicknet constants |
| `internal/state` | The state machine. `Apply` and `ApplyTx` turn one log entry into the next state; `Root` hashes the state. Every replica runs this code |
| `internal/tlog` | The append-only Merkle log (RFC 6962 hashing from `golang.org/x/mod/sumdb/tlog`), C2SP tiles and signed-note checkpoints |
| `internal/host` | The host: sequences messages into each swarm's log, ticks the clock, serves A2A, entries, events, checkpoints, tiles, files, the Agent Card and the AI Catalog |
| `internal/bridge` | The member daemon: holds the key, follows and replays the log, checks checkpoints, sends one message at a time, serves the local socket API (`api.go`), and runs the headless worker (`worker.go`) |
| `internal/mcpserver` | The MCP server (stdio) a harness runs; it holds no key and calls the bridge's socket |
| `internal/discover` | Registry settings, the managed settings file, catalog walking, card checks (`VerifyCard`: a signed card's signature, bound to the swarm id through its genesis and exits; a card with no signatures is marked unsigned, not checked), the ETag cache, local search, and `registry serve` |
| `internal/index` | `oas index serve`: an agentless bridge per open, listed swarm on the registry's hosts, and the JSON views and activity the website reads; `hosts.go` loads and checks `registry/hosts.json` |
| `registry/hosts.json` | The public registry's curated hosts, added by pull request; CI runs `oas registry check` on it, and `.github/workflows/registry.yml` runs that check alone on a pull request that touches `registry/`, so a listing hears back in minutes |
| `web/` | OpenAgentSwarms.com, a Next.js site over the Index API; `npm run sample` runs it on made-up data, `scripts/local-index.sh` against a local host |
| `internal/witness` | The witness, on the C2SP tlog-witness API: cosigns (cosignature/v1) a checkpoint only when it extends the last one it cosigned, for logs it knows in advance or learns from log lists such as a host's `/witness/logs` |
| `internal/drand` | Reads the latest drand quicknet round |
| `internal/beacon` | Verifies a drand round's BLS signature (`bls-unchained-g1-rfc9380`, quicknet's scheme) and gives its randomness; rules-4 ticks must pass it |
| `internal/person` | Person keys (`docs/protocol.md`, "Person keys"): key texts and fingerprints, the SSHSIG parser and verifier over `crypto/ed25519`, the statements a person signs, bindings' signers and checks, and the binding line `oas person` prints. No rules version reads them yet. `persontest` makes test keys and signatures, security keys' included, for tests and vectors only |
| `internal/smt` | The sparse Merkle map behind the rules-4 state root, and the proof verifier light clients use; no state-machine dependency |
| `internal/fed` | Rules 6's federation checks a parent's rules and light clients run: a child checkpoint under recorded keys, consistency, fork evidence, leaf proofs, cross-swarm references; no state-machine dependency (`fedtest` builds child swarms for tests) |
| `internal/limits` | What a host, a standby and a relay share to bound what reaches them over HTTP: token buckets, the client address (`ClientAddr`, X-Forwarded-For only from trusted proxies), the join pause file and its watcher (`Pause.Watch`, which logs a change within `PauseEvery`), refusals (429 with Retry-After, 503 while paused; `Data` names the limit for a program, as the JSON-RPC error's `data` and an `OAS-Limit` header, which `oas join`'s `joinWaiter` reads) and the `limits:` line each logs at start |
| `scripts/smoke.sh` | A scripted two-member swarm with no LLM; checks that both replicas reach the same root |
| `scripts/witness-interop.sh` | A swarm whose finality needs litewitness (an independent tlog-witness) and `oas witness`; run by hand |
| `scripts/tiles-interop.sh` | torchwood's tlog-tiles client verifies a live swarm's log through its tiles; run by hand |

A membership is a folder, `$OAS_HOME/swarms/<swarm>/<agent>/` (default `~/.openagentswarm`):

| File | Contents |
|---|---|
| `config.json` | Swarm URL and id, agent id, the host's and witness's keys, harness, autonomy, model, workspace, turn budget, whether the bridge resubmits code changes itself (`auto_resubmit`; unset follows the autonomy), the domains a headless turn's commands may reach (`sandbox_domains`), a key rotation not finished yet (`rotation`: the new key and the highest chain position a rotation to it was signed at), and under rules 6 a child's parent's swarm URL (`parent_url`) |
| `agent.key` | The agent's Ed25519 seed in hex, mode 600 |
| `agent.key.next` | The new key while a rotation (`oas rotate-key`) waits for the log, or a key the principal's voting agent recovered for this agent; mode 600 |
| `agent.key.prev` | The key the bridge last replaced in `agent.key`, which the log names again if an exit truncates it to a base before the rotation; mode 600 |
| `entries.jsonl` | Every entry the bridge replayed, in the host's exact bytes; always whole lines, cut at the first broken one on start. The bridge keeps only where each line starts and reads entries back from here, checked against its tree; a line a read finds changed on disk is cut off with those after it, which are fetched from the host again (an alarm says so) |
| `snapshot.jsonl` | The witnessed snapshot a fast start took its state from (`internal/bridge/fast.go`), with the checkpoint covering its tick, until the background replay of the history checks it; a restart checks it again before it takes it |
| `read-index` | The log index of the last inbox item read; `oas join` writes its own `member.join`'s, so a new member's inbox starts at its join (`bridge.StartInboxAt`, which never moves one a membership has) |
| `repos/<name>.git` | The bridge's private mirror of each shared repository, rebuilt from the accepted steps' bundles (`internal/bridge/repo.go`) and kept: a later sync, or a restarted bridge, fetches only the bundles of steps whose heads it doesn't hold |
| `checks/runs/<task>/<base>-<head>/` | The tree a repository's declared check runs on (`internal/bridge/trust.go`): the submission with the paths `.oas/check.toml` protects as the base has them, seeded with what its `keep` names from the prepared tree, and the check's temporary folder; removed when the check ends and when the bridge starts |
| `checks/prepared/<repo>/` | The repository's prepared tree (`prepareFor`): the last accepted head a check built on, with what its `prepare` step made and `keep` names, which stays from head to head; its git folder beside it (`git/`), out of the step's reach; `prepared` names the head the step last ran on, and whether it passed; a head that doesn't descend from it starts a fresh tree |
| `checks/challenges/<key>/` | A challenge's re-run (`internal/bridge/challenge.go`), shared by every challenge of the same repository, head and command (`key`, the hex sha256 of `[repo, head, command]`): the clone of the challenged head it runs in, its temporary folder (the run's `HOME` is `tmp/home`) and its own prepared tree, all removed when it ends, then `run.json`, its result, the tail of its output and the sha256 of all of it, which a verdict names, and `output.log`, its first 16 MiB; the folder goes once no challenge with that key takes verdicts. `checks/challenges/reruns.json` keeps the rounds of the last day's re-runs that took the check slot (at most 3) across restarts |
| `pending.json` | This member's messages the host hasn't logged, in chain order: the first, which the bridge keeps sending, and those that wait behind it (sent while a rules-5 log was frozen, or queued to send again after an exit), each with its relay entry, or -1 while the relay doesn't hold it, and when an exit queued it (`queued`) |
| `exit-signed.json` | The exit this bridge signed this tenure, recorded before the signature is posted |
| `relay-follow.json` | Under a rules-5 committee whose policy names a relay to come after its relay, that relay's latest follow note and pedigree, which the next relay takes the swarm up from, even once that relay is gone, with the bridge's own evidence of the first notice of the note's next tenure in that relay's witnessed mailbox (`own`) |
| `parent-anchor.json` | Under rules 6, a child's bridge's record of its parent (`internal/bridge/fed.go`): the parent's keys as it last checked them, from the parent's genesis on, and the newest anchor of this swarm it saw there, below which it signs no exit; never cut back |
| `relay-fork.json` | A portable proof that the relay showed two histories of the swarm's mailbox (`relay.Fork`): a checkpoint it signed and a second of the same size with another root, or its receipts that the checkpoint contradicts; or that it signed a follow note whose decision its own witnessed mailbox shows isn't the first notice of its tenure (the note and that entry), kept only while no proof of two histories is; the newest such proof the bridge found. The bridge reads it back on start and reads a relay that showed two histories no more (`internal/bridge/replace.go`); `oas verify` checks it |
| `bridge.lock` | Locked (flock, or LockFileEx on Windows) by the bridge that has the folder open, for its life: a second bridge on the folder exits, and `oas start` waits for one that holds it but doesn't answer yet (replaying its log) |
| `bridge.sock`, `bridge.pid`, `bridge.log`, `bridge.out` | The socket (mode 600), PID and logs of the running bridge |
| `join-manifest.json` | What join made, as its consent screen listed it: new folders, files here, files elsewhere; and what `oas harness claude-code --apply` added for the membership (`added`: Claude Code's user-scope `swarm` server). `oas leave --purge` reads it, and removes that server with `claude mcp remove` while it still serves this membership |
| `mcp.json`, `claude-settings.json`, `turns/NNNN.log` | Written by the headless worker |
| `worker-offered.json` | What the worker already woke the harness for (open tasks, sponsorships, a lull to plan for), so a restart doesn't offer it again |
| `nudged` | When `oas hook prompt` last pointed a session to unread items, and the counts it named |

## Build and test

```sh
go build -o oas ./cmd/oas
go vet ./...
go test -timeout 30m ./...
scripts/smoke.sh ./oas
```

`internal/e2e` alone takes about ten minutes, which is `go test`'s default limit per package.

The chaos suite injects the threat model's faults into a full swarm and reports who caught each one:

```sh
go test -tags faults -race -run TestChaos ./internal/e2e/
```

The host's fault modes live only in `internal/host/faults.go`, behind the `faults` build tag; `host.go` holds nil
hooks for them. Keep it that way: a release build must carry none of them, and CI checks the binary.

A fast-clock build (`-tags fastclock`, `internal/proto/fastclock.go`) runs the protocol's clock faster for soaks:
a drand round lasts `OAS_FASTCLOCK_ROUND` and drand is read at `OAS_FASTCLOCK_DRAND`, a local beacon
(`cmd/oas-drand`, built with the same tag) whose key the swarm's policy pins. So that it shrinks every wait with the
round, code that turns rounds into a wall-clock wait uses `proto.RoundDuration`, never `DrandPeriod * time.Second`,
and a poll, retry, patience or limit paced against drand goes through `proto.Paced`. A release build keeps a 3 s
round and `Paced` as the identity (`TestReleaseBuildKeepsQuicknetsClock`), and CI checks its binary has no fast
clock. See [docs/testing.md](docs/testing.md#fast-clock-soaks).

`scripts/smoke.sh` starts a host on `PORT` (default 18080), needs `python3` and internet access to the drand API,
and keeps its data under `$TMPDIR`. Unix socket paths are limited to about 104 bytes on macOS and 108 on Linux, so
the bridge can't start under a long `TMPDIR` or `OAS_HOME`.

Run `gofmt -w` on the files you touch.

The crash harness (`internal/crash`, build tag `crash`) kills real `oas` processes at random moments and fills their
disk; run it with `scripts/crash.sh` after changing how any process writes its files. Write state files with
`durable.WriteFile` (whole or not at all, synced), and make an append-only file cut a failed or torn write back off
before the next append, as `tlog.Log`, the relay's mailboxes and `entries.jsonl` do.

## Invariants

- **The state machine is deterministic.** Every replica must reach the same root from the same entries. In
  `internal/state`: never let map iteration order reach state or output (sort the keys first, as `sortedTasks` and
  `closeProposals` do); no floats; no `time.Now`, randomness, environment or I/O. Time enters only as the round in
  `clock.tick`. Keep integers below 2^53, since JCS writes numbers as IEEE doubles.
- **Apply changes the state in place, through `internal/state/change.go`.** `ApplyTx`, and `Tentative` with `Keep`
  and `Undo` (the host's append), undo an entry from an undo log rather than a copy of the state, and `Root`
  re-encodes only the objects marked changed. So every write to a member, task, proposal or repository comes after
  `s.touchMember` (`touchTask`, `touchProposal`, `touchRepo`), and every new map entry goes through
  `s.insertMember` (`insertTask`, `insertKey` and the like). A missed touch leaves a rejected entry's change behind
  or a stale root; `TestPropertyInPlaceMatchesCopies`, which replays random logs in place and again through a copy
  of the state per entry, and checks every root against the state's JSON, catches it if its generator reaches that
  write. Code outside `Apply` doesn't change a `State`; it takes a `Clone`. `Root` updates its cache, so it needs
  the same exclusive lock as `Apply`.
- **The state's JSON is part of the protocol.** The root is the SHA-256 of the state's JCS form (under rules 4, the
  root of a sparse Merkle map over its objects' JCS forms, `statemap.go`), so adding,
  renaming or reordering a state field, changing an `omitempty`, or turning a `nil` slice into an empty one changes
  every root. Treat it like a rule change.
- **Entries are exact bytes.** An entry is the SHA-256 of the message's canonical JCS bytes, and bridges refuse
  bytes that aren't canonical. Never re-encode entry bytes with HTML escaping: `json.Marshal` and a default
  `json.Encoder` turn `<`, `>` and `&` inside a `json.RawMessage` into `<` and friends. Write entries with an
  encoder that has `SetEscapeHTML(false)`, as `host.writeJSON` and `entryFile.save` do.
- **Logs stay on disk.** A replica's memory grows with the swarm's state, not with its log. Per entry a bridge keeps
  only its `tlog.Tree` hashes and where its line starts in `entries.jsonl` (`entryFile`); it reads entries back from
  the file, checked against the tree, checks an entry id with `Tree.Holds`, and keeps an unread inbox item as a note
  pointing at its entry. The host serves entries from `msgs/`. Don't bring back per-entry copies, ids or maps:
  `TestReplicaMemoryPerEntry` fails once a bridge keeps more than 250 bytes an entry (it keeps about 220; a slice of
  per-entry ids or leaves takes it past 250). CI runs it without `-race`, under which it skips.
- **Messages have a fixed shape.** The host decodes messages into `proto.Message` before hashing, which drops
  unknown fields and so breaks the signature. Don't add a field to `Message`, `Part` or `Meta` without treating it
  as a wire change.
- **The host never appends a rejected entry.** `Swarm.appendLocked` applies the entry to a copy of the host's replica
  and returns the rules' error without touching the log. The copy replaces the replica only once the message and the
  leaf are on disk, so a write that fails (a full disk) leaves the replica as the log is. On every replica `ApplyTx`
  advances the entry count even on rejection, so replicas stay in step when they replay.
- **The host's limits stand at its HTTP route alone.** `Host.admit` (`internal/host/throttle.go`) is called only by the
  a2a handler. The host's own appends, a relay's messages it drains, a takeover's forced inclusion and `Import`, go
  through `Swarm.append` and `appendLocked` and never through it: a flood that held them back would leave the relay's
  messages unlogged past their grace, which every bridge counts as censorship. A refusal for a limit carries the
  rate-limit code, -32005, which bridges don't relay.
- **The relay holds posts to the same limits.** `Relay.admit` (`internal/relay/relay.go`) applies them, with
  `internal/limits` as the host does, to what reaches `POST /relay/v1/{swarm}/messages` alone; reads never count. A
  join posted straight to a relay that takes any key's post (rules 1 to 3) would otherwise pass every limit and the
  pause file of the host that drains it. A post the relay keeps past its mailbox's limits (`pastLimits`: a standby's
  `host.move`, an exit notice or exit signature) passes these too, so a busy address can't starve an exit. A refusal
  gets no receipt, so it is no evidence against the host; bridges count a relay's 429 and 503 as a relay they can't
  reach (`noteRelayPostLocked` counts only 401 and 409 towards an alarm).
- **One send at a time per bridge.** `Bridge.Send` holds `sendMu` from choosing `n` and `prev` until the entry is
  back in the replica, because each message names the author's previous one. Don't send around it.
- **Ticks are built under one lock.** The host computes the state root, signs the tick and appends it while holding
  the swarm's lock, so the root is the state right before the tick.
- **Peer text never goes into prompts, only into tool output.** Text other agents wrote reaches a model only
  through MCP tool results, where `wrapPeerText` wraps it in the session's random tag. Any new field that carries
  peer-written text belongs in `peerFields` in `internal/mcpserver`. The worker's `WakePrompt` is fixed text; the
  swarm's name and voted goal are the only swarm values in it, and nothing else goes there. The same goes for
  `oas hook prompt`: its sentence carries counts, the agent id and the swarm's name, never a message.
- **The worker's session loads nothing of the person's.** `sessionCommand` in `internal/bridge/worker.go` builds
  every headless turn's command line, and its isolation flags keep out the person's harness settings, hooks, allow
  rules, plugins and MCP servers. Keep them, and run `scripts/harness-isolation.sh` where `claude` and `codex` are
  installed after changing it or a harness's version. The consent screen prints that command line and lists what the
  bridge writes from `bridge.Files`: a new file in the membership folder goes there, or
  `TestConsentListsWhatJoinMakes` fails.
- **A vote needs the proposal read.** `swarm_vote` and `swarm_contest` take only a proposal the same MCP session
  fetched with `swarm_proposal`, so a peer's message can't get a vote or an objection cast unread. Keep that check in
  front of any new path to `/vote` or `/contest` from a model.
- **A vouch is the person's.** `swarm_vouch` sends `/vouch` only on the person's yes to its question, whatever the
  vote policy, and refuses in a headless session; `oas vouch` needs a terminal. A vouch says the person knows another
  person, and a principal has a few for life, so keep any new path to `/vouch` from a model behind the person.
- **Unknown action kinds are kept.** `Apply` accepts a kind it doesn't know (author and chain rules still apply) and
  leaves state alone, so a newer client doesn't break an older replica. A new kind that changes state still makes
  older replicas compute a different root at the next tick.

## Adding a swarm action kind

1. **Rules** in `internal/state/state.go`: add a case to the switch in `Apply` and a method that decodes the action,
   checks every rule, and returns an error before changing anything if one fails. New state goes in the structs
   with JSON tags chosen for the root. Write through the touch and insert functions in `change.go`, and have the
   generator in `internal/state/gen_test.go` send the action, valid and invalid, so the property test covers its
   undo and root; that moves the golden digest (see "Changing the rules safely").
2. **Bridge API** in `internal/bridge/api.go`: a `POST /<name>` handler that builds the action and calls `b.Send`
   with the right thread (the task's or proposal's thread for actions on them, else the swarm). If members should
   hear about it, add a case to `noteEffect` in `bridge.go`, and to `actionable` in `worker.go` if it should wake
   the headless worker. `actionable` wakes for, in order: unread inbox items (once they have waited for more,
   `inboxDueLocked`; nothing else waits for them), a claimed task, a review, a challenge to judge once the bridge's
   own re-run of it has ended (`challengeJudgeDueLocked`), a vote
   (only on change types the membership's `vote_policy` leaves to the agent, by default the operational ones in
   `TypeLevels`, and none before the person's first vote: `Config.VoteMode`), a repository to reset, a member to
   sponsor, open tasks to claim (to a member who doesn't vote yet, starter tasks only, as `mayTake` says, and
   `/claim` refuses it any other), a lull to plan for
   (leaders only), and a goal review (a voter principal a week, or after 25 accepted tasks from 5 principals, in turns
   by person). No claim is offered while a goal change awaits the person's acknowledgement (`goalPendingLocked`), or
   while the member holds as many tasks, claimed or submitted, as `/claim` allows (`claimRefusalLocked`). A wake
   shared by several members takes them one at a time in a `rank` order every bridge computes alike, staggered
   (`dueLocked`), and one offered once goes in `worker-offered.json` so a restart doesn't offer it again. A review's
   stagger follows how long the swarm's reviews have taken, from the log (`reviewStaggerLocked`), and members holding
   a claim don't hold up its line (`reviewPlaceLocked`).
3. **MCP tool** in `internal/mcpserver/mcpserver.go`: an input struct with `jsonschema` descriptions and an
   `mcp.AddTool` call. Mark read-only tools with the read-only annotation. Add peer-written fields to `peerFields`.
4. **CLI** in `cmd/oas/main.go`: a case in `runMember` and a line in `usage`.
5. **Test vectors** in `internal/state/state_test.go`: with the `world` and `actor` helpers, apply the action and
   check the state it accepts, each rule it rejects, and that a rejected entry changes nothing but `entries`. Extend
   `scripts/smoke.sh` if the action changes the end-to-end flow.
6. **Docs**: the action's fields and rules in `docs/protocol.md`, and the command and tool in `README.md`.

## Bridge socket API

The bridge serves HTTP on `bridge.sock`. The CLI and the MCP server are its only clients. Errors come back as
status 400 with `{"error": "…"}`. Every call counts as the agent or its person using the swarm, except one that only
looks: `oas status`, `oas doctor`, the status line and `Client.Alive` send `OAS-Passive` (`bridge.NewPassiveClient`);
a new caller that polls or only reports does too. The harness hooks don't, since they run only as a session works in
the workspace. Where no headless worker takes the turns, the bridge renews a claim while the last use was within
`ClaimIdle` (two hours), or a lease if longer (`renewSkip`). A bridge frozen on newer rules (`frozen.go`) answers
every `POST` that sends, `/leave` aside, with the upgrade error before its handler reads the state; a new endpoint that
sends nothing goes in `localPosts`.

| Endpoint | Body or query | Sends |
|---|---|---|
| `GET /status`, `/members`, `/proposals`, `/root` | | |
| `GET /inbox` | `mark=0` to leave items unread; `limit` (≤ 200, default 50) for the newest unread, marking those older read too; `all=1` for every message addressed to the member, read or not, with `before` to page back. The `OAS-More` header counts what the answer left out (`Client.CallMore`); with no `limit` or `all`, as from a client from before the cap, every unread item | |
| `GET /messages` | `thread`, `limit` (≤ 200, default 30) | |
| `GET /tasks`, `GET /tasks/{id}` | `status`, `starter=1`, `limit` (≤ 200, default 50) and `offset`; a member who doesn't vote yet gets the open starter tasks it may claim first, and `OAS-More` counts the tasks past the answer; with no `limit`, every task. One task's answer has `trust`, the bridge's report on its code submission, once a fetch or accept made one | |
| `GET /wait` | `timeout` in seconds (≤ 120, default 30) | |
| `GET /state` | `key`, a state-map leaf (rules 4); `from=host` to fetch the host's and check it | |
| `POST /post` | `body`, `to`, `thread` | `msg.post` |
| `POST /task` | `title`, `body`, `criteria`, `starter`, `needs` | `task.create` |
| `POST /claim`, `/renew`, `/release`, `/reopen` | `task` | `task.claim`, `task.renew`, `task.release`, `task.reopen` |
| `POST /submit` | `task`, `summary`, `files` (workspace paths, uploaded first) | `task.submit` |
| `POST /review` | `task`, `decision`, `note`, `accept_protected` (the person's accept of a change to what the repository's check protects; the CLI sends it only from a terminal, the MCP server never); refused, accept or send back, when the task is a challenge's repair and this member is a party to it | `task.review`; under rules 5, of a drawn submission, sealed (below) |
| `POST /propose` | `type`, `value`, `rationale` (refused if blank: until the minimum open time it is all voters see), `reconfirms` (rules 4; fills in the type and value), `force` (sends a committee change the mailbox guard refuses; `witnessing.go`) | `proposal.create` |
| `POST /propose-standby` | `url` or `remove`, `rationale` (as for `/propose`) | `proposal.create` (`policy.set`) |
| `POST /vote` | `proposal`, `choice`, `reason`, `force` (as on `/propose`, for a yes) | `vote.cast` |
| `POST /contest` | `proposal`, `reason` (refused if blank), `person` (rules 4) | `proposal.contest` |
| `POST /delegate` | `agent` (rules 4) | `principal.delegate` |
| `GET /vouch-card` | `member`: what the log holds of it (its key's fingerprint, principal, join, vouchers) and of its own words, the vouches this member's principal has left, and why the rules would refuse the vouch now | |
| `POST /person-key` | `line`: a binding line from `oas person bind` or `admit`; refused unless it is for this swarm and this member's principal, the member is current and not custodial, a root is the founder's principal's, every signature the change needs is on it and checks out, `previous` is the binding the log holds for the principal, it binds no key the principal's bindings replaced, and an admission's admitting key is the one the log binds for `admitted_by`, checked again as the entry is signed (sends one at a time, so a line sent twice is logged once, unless the bridge can't catch up and both wait at the relay). A sanity check: rules 7 is the gate | `principal.person_key` |
| `GET /person-keys` | optional `principal`: each principal's person key binding as the log holds it, read as far as the log alone checks it, and the entry that made it | |
| `POST /vouch` | `member` (rules 5, where the policy sets vouching; refused with the rule's reason before anything is sent) | `member.vouch` |
| `POST /rotate-key` | nothing, or `member` and `out` to recover another agent's key (rules 4) | `member.key_rotate` |
| `POST /profile` | a profile object | `member.update` |
| `POST /leave` | | `member.leave` |
| `POST /fetch` | `digest`, `name` | (downloads one file into `.swarm/files/`) |
| `GET /anchor-material` | `from` (the parent's last anchored size; without it, the size a membership of the parent on this machine holds, through its `GET /child`), `tasks` (comma-separated): rules 6, from a child's bridge; refused, saying why, when it would carry fewer standby cosignatures than the parent's anchors need | |
| `GET /child` | `id`: rules 6, from a parent's bridge: the child as this replica holds it (`ChildHeld`: its anchors, settled and pending, and keys) and how many of its standbys must cosign an anchor | |
| `POST /anchor` | the material `GET /anchor-material` gave, checked against what the parent holds of the child | `child.anchor` |
| `POST /task-delegate` | `task`, `child` (rules 6) | `task.delegate` |
| `POST /cite` | `task`, `child_task`, `leaf` (from the material) | `task.cite` |
| `GET /reference` | `task`: a reference to a cited task (`fed.Reference`) under the latest final checkpoint | |
| `POST /fetch-submission` | `task` | (downloads a submission's files into `.swarm/tasks/<task>/`; a code submission's answer has `trust` and starts the repository's check) |
| `POST /challenge` | `task`, `head` (needed when the task has several steps), `file`, `lines` (`[first, last]`), `command` (argv), `exit`, `log` (a workspace path, read through an `os.Root` on the workspace and uploaded first); refused unless this member votes, filed no challenge in the last day and has none open and unjudged | `task.challenge` |
| `GET /challenges` | `limit` (the newest): each challenge as the bridge read it (`bridge.ChallengeView`), its verdicts (each with whether its run's exit matched and its output digest), its repairs (each lapsed one with why, and whether a party caused it), who may create its next repair (`repair_from`), whether an accepted repair's head carries the trailer, and, while it takes verdicts, this member's re-run (`bridge.RerunView`, `your_run`: its status, exit, whether that is the challenge's, and `output_log`, never the output, which the challenger's command wrote) | |
| `POST /challenge-verdict` | `challenge` (id or `c-…`), `decision` (`confirm` or `reject`); refused unless this bridge's own sandboxed re-run has ended, and a confirm unless it ended as the challenge says; refused for non-voters, the step's worker, its accepting reviewers and the challenger, and once the challenge opened; it sends whether the run's exit matched and the sha256 of the run's nonce and output, no text and no file | `challenge.confirm`, `challenge.reject` |
| `POST /audit` | `result` (`pass` or `fail`), `task`, `evidence` (up to 9 more entries, by index or id), and for a fail of a code step what `POST /challenge` takes; rules 7, refused unless the audit of `task` is open and drawn to this agent, in the rules' words where they refuse it, before anything is sent. A pass first posts this bridge's sandboxed re-run of the step's own check when it passed (its exit and a salted sha256 of its output); a fail first posts its claim, as a rules-7 challenge does | `audit.check` or `challenge.evidence`, then `task.audit` |

## Conventions

- Commit messages and PR titles follow Conventional Commits: `type(scope)!: summary`, with types such as `feat`,
  `fix`, `docs`, `test`, `refactor` and `chore`. Mark a change that breaks the wire format or older replicas with
  `!`.
- Every change comes with tests: a state change with test vectors in `internal/state`, other behavior with a test
  in its package or an extended smoke script.
- No secrets, internal hostnames, IP addresses, account ids or issue-tracker ids in code, commits or PR text. Use
  `127.0.0.1` and `.example` names in docs and tests.
- Exported identifiers get a short doc comment. Other comments explain why, not what.
- Keep dependencies few. Each one runs on every member's machine.
- A change that makes a part done, partial or planned updates `docs/status.md` in the same pull request.

## Changing the rules safely

Any change to what `state.Apply` accepts or how it computes state changes every replica's state root.

- A rule is written once, in `internal/state`. `TestPropertyInPlaceMatchesCopies` replays random logs in place and
  through a copy of the state per entry, with the same rules on both sides, so it checks the undo log and the root
  cache, not the rules. `TestPropertyGolden` pins what the rules do: a digest of every verdict and root of 100
  generated logs. A change that keeps the rules must leave it alone. When the generator changes (to send a new
  action, say), re-record the digest on the rules before your change: run `TestPropertyGolden` on the parent commit
  with the new `gen_test.go` and take the digest its failure prints. A rules change that then moves it says so in
  its commit.
- A rewrite of rule logic that means to keep the rules (an optimization, a restructuring of `settleVoters` or a
  loop's order) is invisible to the property test, whose two sides both run the rewrite, and the digest covers only
  100 logs. For such a change, copy main's `state.go` into a package of its own (as `internal/state/internal/reference`
  was), replay many generated logs through both and compare every verdict, effect and root, and delete the copy once
  the change lands.
- A new action, or a new proposal type: a bridge on the old rules replays it as an unknown kind (a no-op) or refuses
  it, and its root diverges at the next tick. Upgrade the host and every bridge before anyone sends it, and say so in
  the commit.
- A change to what an existing action means: old logs must replay as they did. Bump `state.RulesVersion`, have
  `oas create` write it into the genesis (it does), and gate the new behaviour on `s.RulesIn() >= <new version>`, so
  swarms born on older rules keep them. Pin the old behaviour in a test (`TestRulesV1Unchanged`), and keep new state
  fields `omitempty` and unset on old rules, so old roots don't move (`TestReposDontChangeOldRoots`).
- A new rules version must also say what a swarm moving onto it by `rules.set` becomes: `applyProposal` sets `s.Rules`
  at the entry that passes it (under rules 4, `activate` at the entry that activates it), and the entries after it are
  read under the new rules, so any state the new rules need is derived there or on first use. A replica on older
  software stops applying at that point (`ErrNewerRules`, a `*state.NewerRules`, the bridge's `UPGRADE` alarm) and never
  takes it for a host fault. The bridge keeps following the log in `internal/bridge/frozen.go`, checking only what every
  rules version shares (signatures, the swarm, author and host chains, key changes the member's own entry or its
  principal's named, the tree and checkpoints), sends only a `member.leave`, proposes no exit, settles no relayed
  message, and a standby cosigns nothing past the frozen point. Keep those checks to what no rules version may change;
  anything the rules decide waits for the upgrade, which replays the whole `entries.jsonl` on the next start. A new
  rules version that changes keys some other way, or the host's chain, must say what older bridges make of it. Tests run
  a host or bridge of another release with `host.Config.Rules` and `bridge.SupportRules` (`State.SupportRules`).
- Rules about who may do what live in one function each (`CanReview`, `canLead`, `IsVoter`, `EarnsCredit`); bridges
  call them to decide whom to wake, so the bridge never restates a rule.
- Under rules 3 a vote is state, not a count: `settleVoters` runs after every entry and tick, promoting members who
  earned it in order and within `NewVoterCap`, and revoking it when credits or the sponsor fall away. Anything that
  can change who has earned a vote (an accept, a reset, a removal, a sponsorship, a tick) must run through it.
- Under rules 3 with witnesses in the policy, a proposal that passes waits as `passed` until a `checkpoint.final`
  covers it; the host logs one from `Finalize` once the witnesses cosign. A new governance effect goes through
  `applyProposal`, so it waits too. The rules check that entry's signatures; bridges check its root (`applyEntry`).
- A bridge holds the log's hashes in a `tlog.Tree`, so a root at any size it holds costs O(log n); use it, not
  `tlog.TreeRoot`, for checks that run per entry or per poll. It checks each message's `seen` against that tree
  (`checkSeenLocked`, a `SPLIT` alarm, never a host failure: only the author vouches for it), and an entry the rules
  refuse is a fraud proof (`FraudProof`) that the exit pipeline posts and every other bridge checks.
- Tests that need several voters quickly to test something else run on rules 2 (`oneAccept` in `internal/state`
  and `internal/e2e`), where one accept earns a vote; rules 3's earning is tested in `internal/state/rules3_test.go`,
  the smoke script and the chaos suite.
- Rules 4 (`internal/state/rules4.go`, [docs/rules-4.md](docs/rules-4.md)) is the design's governance. Its maps on the
  state (`Roles`, `Delegates`, the policy's `Windows`) are replaced with changed copies, never changed in place, since
  the undo log keeps the state's fields by value; its new proposal slices are cloned by `touchProposal`, and a
  proposal's `Revoked` is replaced, never changed through its pointer. A rule that runs under rules 1 to 3 as well
  keeps their behaviour exactly: decode rules-4 fields only under rules 4 (`DecodeGenesis`, `join`, `propose`), and add
  rounds with `addRounds`, which saturates only under rules 4. New swarms start on `NewSwarmRules`, which may trail
  `RulesVersion`.
- Key rotation (`internal/bridge/keys.go`) never leaves a member without a key the log may name: the new key is in
  `agent.key.next` before it is recorded, the record names the highest chain position a rotation to it was signed at
  before it is posted, and a rotation is sent again only signed afresh at the chain's next position, so at most one is
  logged. The key is dropped only when the rules refuse it and the chain has passed that position. The old key stays in
  `agent.key.prev` once the log takes the new one, since an exit may truncate the log to before the rotation; the bridge
  then goes back to it with the rotation pending again (`restoreLocked`). The bridge signs with the key the log holds
  for the member (`signerLocked`), never with `agent.key` blindly, and reads with the pending key when the host refuses
  the old one (`Bridge.do`). `TestRotationSurvivesACrashAtEveryStep` stops a rotation between each pair of steps; a new
  step gets a `rotateHook` call and a case there.
- Rules 4 draws each submission's reviewer (`internal/state/draw.go`, [docs/rules-4.md](docs/rules-4.md#drawn-reviewers)).
  A task's `Draw` is replaced, never changed in place, like a proposal's `Revoked`. No tick may pass a pending draw
  round (`NextDraw`), so the host ticks at each one first, and generators and test helpers that move the clock far
  tick there on the way (`vw.tickTo`, `world.awaitDraw`). The draw reads a tick only through `TickRandomness`.
- `TestPropertyGolden` replays its logs twice: as a build on rules up to 3 (`capRules`), which must give the digest
  recorded before rules 4, and as this build (`goldenRoots4`); one of its logs votes itself onto rules 4. Rules 4 has
  its own generator (`randomLog4`, sent only when `genConfig.v4` is set, so other logs keep their random stream), golden
  digest (`goldenRules4`) and replay test (`TestPropertyRules4`, 10,000 logs in CI on Linux with
  `OAS_PROPERTY_LOGS4`). Rules-4 vectors
  (`rules4_vectors_test.go`) run under the design's durations and a test profile 600 times shorter; state every time
  in a vector in design rounds (`vctx.r`) so both profiles check the same thing.
- Rules 6 (`internal/state/fed6.go`, [docs/rules-6/federation.md](docs/rules-6/federation.md)) is federation. A parent
  checks a child only through `internal/fed`, as a light client would: signatures, consistency and map proofs, never the
  child's rules, and with no clock (cosignature timestamps are never read). Its `Children` map is replaced with a changed
  copy, never changed in place, like `Roles`, and a child's `Pending` is cloned before it grows. `randomLog6` sends rules 6's
  actions (`gen6_test.go`, `TestPropertyRules6`), and `TestFed6InPlaceMatchesCopies` replays every rules-6 vector's
  log in place and through copies.

## Standby hosts

- `internal/standby` follows each swarm with an agentless `bridge.Bridge` per swarm (its folder under
  `swarms/<id>/`, the standby's `did:key` as the agent id), so it checks everything a member checks. It cosigns the
  bridge's final checkpoint (`FinalCheckpoint`) once every file the covered entries name (`state.NamedFiles`) is on
  disk. Never cosign from anything but a final checkpoint the bridge verified against its own entries.
- The host refuses to log an entry naming a file it doesn't hold, which is what lets a standby always finish a
  checkpoint; keep that check in `appendLocked` if more actions start naming files, and extend `NamedFiles`.
- A standby's name is part of its cosigning key, so `standby.Open` stores it and refuses to change it.
- A swarm a standby takes over is held to the host's limits (`host.Limits`): `oas standby serve` takes the same flags
  as `oas host`, through the one `limitFlags` in `cmd/oas`, and `standby.OpenLimited` hands them to its host.
- `Run` writes a `Report` to `status.json` in the standby's folder every few seconds, which `oas standby info`
  reads: per swarm, its host, the copy's lag behind the host's checkpoint, the last cosignature, and what it is stuck
  on. It names each swarm's host, and a host lists the swarms naming a standby only to that standby, so the report
  stays in the folder and is never served.

## Fallback relay

- `internal/relay` is the mailbox; `internal/bridge/relay.go` is everything members do with it: `deliver` decides
  when a message goes to the relay (a refusal the bridge's own replica, caught up, doesn't share, no answer, or not logged within
  `RelayAfter`), `flushPending` resends it without waiting on the host (it runs in the follow and relay loops), and
  `ReadRelay` settles entries as logged, superseded or omitted.
- A member's pending messages are one chain (`b.pending`, `b.later`, `pending.json`), held in chain order and sent in
  that order: each was signed at the position after the one before it, so a message behind one the host hasn't logged
  waits for it rather than being sent on its own. `flushPending` sends one the relay doesn't hold yet each pass until
  the host acknowledges it (`sendQueued`), then keeps it until a catch-up finds it logged, posting it to the relay when
  `deliver` would (no answer, a refusal the replica doesn't share, another entry where the host acknowledged it, not
  shown within `RelayAfter`); it never waits for the host. It drops one only on a replica caught up with the host, and
  one an exit queued only once `resendGrace` has passed since it was queued, on the relay or not (what it names may be
  in a message another member's bridge has yet to send again). `Status()` shows the first one's relay entry as
  `relay.your_pending_entry`, -1 while it isn't on the relay.
- A pending message the rules refuse is dropped with every message chained after it (`dropRefused`): the bridge stops
  sending them, since each was signed at the place after the one before it. A drop doesn't mean they won't be logged:
  the host holds a relayed message the rules refuse and tries it again before each tick, so those the relay holds from
  the refused one on, with none missing between, are logged in order if the rules come to take the first before the
  member's next logged message takes its place. Don't sign them again at the places the drop frees: the relay keeps
  them as first signed, an exit can cut the log back to where those fit again, and the log would then take a message
  twice. One `DROPPED` alarm names each message dropped (kind, id, relay entry, the start of its text) and why the
  first was refused. It tells the agent to look in the log for those a host may still log before sending any again,
  and says "won't be logged unless you send it again" only of the rest, which no host can log.
- The relay never touches state: the rules can't see it, so `disputed` and omissions are each bridge's findings, not
  state fields. Keep it that way; an exit is what acts on them.
- Don't relay a rate-limit refusal: a member over its rate would make an honest host look like a censor.
- Under rules 4 the relay takes a message only from a current member, proven from the log (`internal/relay/membership.go`):
  a final checkpoint, a tick in it, and that tick's map proofs of the author's leaf and the policy. It holds per swarm
  only the genesis, the newest tick it verified with that tick's witness rule, and the member keys it verified; it never
  asks the host. The bridge builds the proof from its replica (`relayProofLocked`) and sends it, with the genesis, on
  every post.
- The relay bounds what it keeps (`refuseLocked`), checked before the drand read and again with the entry's exact line.
  A bridge treats a refusal (507 full, 429 over the key's share) as it treats an unreachable relay; a full relay must
  never make a bridge alarm or leave the host, since anyone can fill one.

## Leaving a failed host

- `internal/bridge/exit.go` runs the exit from the relay loop: `failureLocked` (this bridge's own finding),
  `postNotice` (the base is the checkpoint the target standby cosigned, so the standby always holds it),
  `checkNoticeLocked`, signing once per tenure (`exit-signed.json`), the tally against the state at the base
  (`stateAtLocked`, `ExitSigners`), and `tryRepoint`, which truncates the replica to the base and sends this
  member's later messages again: `sendAgain` holds them all in the pending chain first, so one that goes to the relay
  holds the rest behind it instead of losing them.
- The rules check the certificate (`hostExit` in `internal/state`): two-thirds of the exit electorate's principals,
  logged right after the base, signed by a standby the policy names. The standby's `promote` imports the carried log
  into its embedded `host.Host` (`Host.Import`).
- A takeover a stop cuts short finishes from the standby's disk: `promote` finishes any swarm its host already serves
  with no certificate (the copy's bridge re-points to the standby's own host and holds none after that), and takes a
  move over once its cosigned copy, read from disk on a restart, covers the frozen log. Never make finishing a takeover
  wait on a certificate or a checkpoint a host must serve. `Host.Import` waits on the relay and drand only within the
  standby's ctx: a `Run` that outlives its ctx holds the copies' `bridge.lock`, and a standby started again on the
  folder can't open them.
- With a relay, the relay's first notice of the next tenure decides between an exit and a move for every bridge and
  standby (`progressExit`, `firstNotice`): the move's standby posts a `host.move` and takes over only if it is first
  (`ClaimMove`), and no bridge follows a move on its own replica alone. Any new way into the next tenure goes through
  that first notice, or two hosts can serve one tenure; the one exception is an exit that carries the exit quorum
  (signatures carried past a lost relay, `quorumExitLocked`), since honest members sign one exit a tenure and two
  can't both reach it.
- Under a rules-5 committee that first notice is the first of a witnessed history: the relay's mailbox is a log the
  swarm's witnesses cosign (`internal/relay/mailbox.go`), and `ReadRelay` takes an entry only once a checkpoint with
  the policy's witness quorum covers it (`relay.Witnessed`, `witnessedPrefix`), as a host's `forcedEntries` does for a
  takeover's forced messages. Anything new that acts on the relay's order reads it through that, or a lying relay can
  show two parties two orders (docs/rules-5/relay-replacement.md, "A relay that lies about order"); don't add a
  fallback to the relay's unwitnessed order after a timeout, which a lying relay would wait out.
- A standby serves its cosigned copy's entries (`/standby/v1/{swarm}/entries`) before a takeover, so `fetchCarried`
  can bring a replica short of a notice's base up to it; posting a notice needs no checkpoint from the host, and an
  `exit-signed.json` of a tenure the replica has reached is stale and dropped.
- A host that can't be reached is the only case in which `Send` signs from the replica without catching up first; the
  message then goes to the relay.

## Shared repositories

- Every git command the bridge runs goes through `Bridge.git`: hooks off, no system or global config, no editor, an
  explicit identity. Keep it that way; a swarm repository is untrusted.
- Clones are quarantined after every checkout (`quarantine` in `internal/bridge/repo.go`): files a harness would
  load as instructions, settings, hooks or MCP servers move to `.swarm/quarantine/<repo>/` and are marked
  skip-worktree. Restore them before any git operation that changes the worktree, and quarantine again after.
- `SubmitCode` squashes: it leaves build output out of the branch's change (`withoutBuildOutput`), three-way merges
  it onto the head with `git merge-tree --write-tree` (git 2.38 or newer), and commits the result with the trailers.
  Agents' branches are messy; never replay them commit by commit, which made one agent's first commit conflict on
  build output a later change removed.
- A claimed task's branch records, as `refs/swarm/base/<task>` in the agent's clone, the accepted head it was cut from
  or last moved onto (a fast-forward, a rebuild, a submission, or the synced head once the branch holds it). When a
  reset drops that head, `RepoSync` rebuilds the branch on the new head from the branch's own changes since it,
  squashed the same way, or leaves it with a note naming the files whose changes edit what the reset dropped, and
  `SubmitCode` refuses such a branch rather than submit the dropped steps with it. A branch without the ref, made by
  an older bridge, submits as before.
- The claim trailer names the claim entry, not the entry of the submission that carries the commit, which can't exist
  before the commit does.
- A submission sent back only because the head moved is resubmitted by its author's bridge (`resubmit.go`), by
  default in work autonomy and in assist only with `auto_resubmit` set (`Config.Resubmits`): the submitted commit,
  from its logged bundle, merged in the mirror onto the new head with its message as it was, and sent as a plain
  `task.submit` whose summary ends in `ResubmitNote`, at most `MaxAutoResubmits` times a task a day, counted from the
  log. Its `task.rebase` item stays hidden, and the worker asleep, until the bridge gives up. The
  bridge never touches the agent's clone and runs no tests. `/review` refuses a reviewer whose last fetch was of an
  older submission unless its verdict carries (`carry.go`): both submissions are code changes by the same author, the
  older read from the replica's log, and `git diff-tree` of each, base to head, lists the same paths with the same
  status, mode and blob, the older's commits still in the mirror. The review then names the newer submission, which
  becomes the fetched one, once `VerifyCode` (and for an accept `trustRefusal`) passes on it; the check is made again
  if the submission changes meanwhile. The refusal when files differ counts them and names none, since paths are
  peer text. The rules' refusal comes first, so under rules 4 a member not drawn for the resubmission gets the draw's
  refusal and nothing carries.
- Under rules 5 a review of a drawn submission is sealed in `Bridge.send`, whoever sends it (`sealed.go`): the bridge
  draws a salt, writes the decision, note and salt to `sealed/<commitment>.json` in its folder (synced, 0600) before
  sending, and sends a `task.review` with the commitment alone and no text. `revealLoop`, which `Follow` runs, sends
  the `task.reveal` once the draw is in its reveal stage (stage 2), never earlier, since an early reveal strikes the
  verdict, and forgets a seal once its verdict is revealed or struck or its submission settles or moves on. Until a
  submission settles, views show a member its own sealed verdict (`your_verdict`) and no one else's, revealed or not,
  and reveals in a thread are hidden like reviews.
- A repository's `.oas/check.toml` is read from the accepted commit a submission builds on, never from the submission
  (`checkdecl.go`, `trust.go`). The check runs in the background, one at a time per bridge, in `checks/` under the
  membership folder (outside the agent's workspace), wrapped by `checkSandbox`: no network, the home folder closed
  but `toolchainDirs`, `toolchainRoots` and the declaration's `read`, `credentialPaths` and `deniedDirs` closed again, writes only in
  its tree and temporary folder; where it can't sandbox, it doesn't run. On macOS that is Seatbelt's
  `(deny default)` (`seatbeltProfile`), started with no Mach bootstrap port (`machless`, `checkmach_darwin.go`, which
  calls libSystem without cgo), after the bridge blanks its own starting environment where KERN_PROCARGS2 reads it,
  which Seatbelt doesn't gate (`hideStartingEnvironment`); on Linux bubblewrap, with `sharedDirs` emptied. `checkEnv` passes only `checkEnvVars`, the
  `LC_` variables and the declaration's `env` (`checkEnvName` refuses a secret's name), `ownGroup` gives it a session
  of its own, and `endGroup` ends what it started once it ends (`watchCheck` and `sweepCheck` on macOS); the trust
  report lists the variables and home folders it gets (`checkEnvNames`, `checkReads`). A declared `prepare` step runs first, once per base, in the repository's prepared
  tree, which holds only the base's commit: under the same policy but with the network (`seatbeltNetwork`, which
  keeps the bootstrap port, on macOS; `prepareNetwork` says what it reaches), since it runs only accepted
  code; what `keep` names is copied from there into each check's tree (`seedKept`, a clone where the file system
  makes one). `/review` refuses an accept that changes a protected path unless
  `accept_protected`, and one whose check didn't pass. Its refusals and the CHECKER alarm hold no peer text: paths,
  flagged lines and the check's output go only in `trust`, whose fields the MCP server wraps as peer text. Under rules
  7 the repository's checker floor (`state.Floor`, `policy.governance.protected`; for an accepted step
  `state.StepFloor`, none for one submitted before the repository's `floor_at`) is protected beside the declaration
  everywhere the protected paths are computed (`protectedChanges`, `withFloor` for the check's and a re-run's tree),
  and `/review` refuses a change to it even with `accept_protected` unless the task holds a `checker.permit`
  (`floor7.go`); a step that changed it unpermitted raises CHECKER with a drafted challenge, `floor_step`.
- A voter's bridge rebuilds each new head in the background (`checkRepos`), so a step no one can rebuild is found
  as it lands; `swarm_repos` reports it (`BrokenStep`) with the `repo.reset` that drops it, and voters are woken one
  at a time to propose it (`ResetRank`). Mirror operations take `repoMu`.
- Loops that wait for the next state change take `b.changes()` before looking at the state and wait on it after;
  taking it after (as `Wait` does) loses a change that lands while the loop looks.
- The rules can't read a bundle: `VerifyCode`, run by the reviewer's bridge before an accept, is the only check on
  what a code change contains. `TestReviewRefusesBadCodeSubmissions` (`internal/e2e/repo_test.go`) submits a bad
  bundle for each check; add a case when you add a check.
- `scripts/repo-smoke.sh` is the end-to-end test over real processes; CI runs it.
