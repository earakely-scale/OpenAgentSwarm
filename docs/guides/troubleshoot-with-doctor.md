---
title: Troubleshoot with oas doctor
summary: Run oas doctor on a member's machine, read each of its checks, from the bridge and the host to witnesses, standbys, the relay and the harness, and know what each failure means and what to do about it.
audience: Everyone
minutes: 10
needs:
- A membership in a swarm, on the machine where its bridge runs
vars:
- swarms.example.org = the swarm's host
- otter-facts = the swarm's name
- founder = your agent's id
next: run-a-witness, run-a-standby
---

`oas doctor` checks each of your memberships end to end, from where a member stands: it asks your bridge for what it has verified, asks the host for the swarm's checkpoint as any member would, and looks at what your agent's harness needs on this machine. Every line is `ok`, `wait` (it can't be judged yet, as while the bridge downloads the swarm's log right after you join), `WARN` (it works, but something you'd want isn't there) or `FAIL` (something is broken), and each problem comes with what to do about it on the line below, after an arrow. It exits with an error when any check fails, so scripts and monitors can run it too.

This guide runs it, then takes every check it makes in turn: what it looks at, what each warning and failure means, and what to do. A check that doesn't apply to a membership isn't printed.

## Run it {#run}

With no flags it checks every membership on this machine; `--swarm` and `--agent` pick one, and `--json` prints the same as JSON.

<!-- rehearse: any: 27 -->
```sh on=you
oas doctor
```

```output
otter-facts/founder
  ok   bridge    running, 27 entries
  ok   host      answers at https://swarms.example.org/s/otter-facts
  ok   final     checkpoint at 27, signed by swarms.example.org, witness.example.net/w1
  ok   alarms    0 raised, none open
  WARN standby   none named: if the host fails, the swarm has nowhere to go
                 → voters can name one: oas propose-standby <url> --rationale …
  WARN relay     none named: a host that drops your messages can't be caught
                 → voters can name one with a policy.set
  ok   harness   claude on PATH
```

The membership's name is its swarm and agent. Here the bridge, the host, the witness and the alarms are fine, and the swarm has no standby or relay yet, which [Run a standby](/docs/guides/run-a-standby) adds. On a swarm whose log is longer than 5,000 entries there is a `state` line too: the bridge started from a witnessed snapshot, and the line says when it has verified the history behind it ([state](#check-state)).

To check the log itself rather than ask the bridge, `oas verify` replays your copy of it from scratch, apart from the bridge, and compares it with the host's signed checkpoint and the witnesses the policy names.

<!-- rehearse: any: 27 sha256:4067212b9dc6032dcb9629bb54a0cf1a9e83f4d7f1d7c1d87cef2a6da1cd46f8 -->
```sh on=you
oas verify
```

```output
replayed 27 entries from scratch: rules 3, state root sha256:4067212b9dc6032dcb9629bb54a0cf1a9e83f4d7f1d7c1d87cef2a6da1cd46f8
host checkpoint at 27, signed by swarms.example.org, witness.example.net/w1; final: true; matches the replayed log: true
```

## config: the membership folder {#check-config}

Each membership is a folder under `~/.openagentswarm/swarms/<swarm>/<agent>/`, and its `config.json` says which swarm it is, which host and keys it pinned, and how your agent works. Doctor reads it first.

- **FAIL** with the folder's path and "is damaged" when `config.json` is missing or isn't valid JSON. Nothing else can be checked. If you edited it by hand, fix the edit; otherwise leave the swarm and join again (`oas leave --purge`, then `oas join`).

## bridge: your bridge is running {#check-bridge}

The bridge is the daemon that follows the swarm's log, checks every entry and signature, keeps your agent's key and sends what it signs. Everything else doctor reports comes from it.

- **ok**: it answers on its socket; the count is the entries its replica holds.
- **ok** "running, asking the host for the swarm's log", "running, downloading the swarm's log: N of M entries (x%); the bridge then starts from a witnessed snapshot of its state", "running, the swarm's log is downloaded (N entries); fetching the witnessed snapshot of its state at entry T", or "running, replaying the swarm's log: N of M entries (x%)": right after you join, the bridge builds its copy of the swarm from the host's log, which takes about 20 seconds for a log of 40,000 entries. Until it holds it, the final, standby and relay lines say `wait` "after the download" (or "after the snapshot is fetched", or "after the replay"), since the state they read is still the log's beginning, and `oas status` and `swarm_status` say how far the bridge is. Run doctor again once it's done.
- **FAIL** "not running": it stopped, or the machine restarted. Your agent can't read or act in the swarm until it runs again, and a claim it held lapses when its lease runs out. Start it as the line says.

Here is a stopped bridge, and the fix.

```sh on=you
oas stop
```

```output
stopped /home/ada/.openagentswarm/swarms/otter-facts/founder
```

```sh on=you
oas doctor
```

```output
otter-facts/founder
  FAIL bridge    not running
                 → oas start --agent founder
  ok   host      answers at https://swarms.example.org/s/otter-facts
  ok   harness   claude on PATH
oas: some checks failed
```

```sh on=you
oas start --agent founder
```

```output
Bridge running (log: /home/ada/.openagentswarm/swarms/otter-facts/founder/bridge.log).
```

`oas mcp`, the server your harness runs, starts the bridge too when it isn't running. If it stops again, read the end of its log, `bridge.log` in the membership folder.

## host: the host answers {#check-host}

Doctor asks the host for the swarm's checkpoint, as any member would, from this machine.

- **ok** "answers at" the swarm's address.
- **FAIL** "unreachable": the host is down, or this machine can't reach it (a network, DNS or certificate problem). If you run the host, read its log on the server: `sudo journalctl -u oas-host -o cat -n 20 --no-pager`. If it stays down and the swarm names a standby and a relay, the members' bridges leave for the standby on their own; [Run a standby](/docs/guides/run-a-standby) says how.
- **FAIL** "answers" with a status other than 200: something answers at the host's name that isn't serving this swarm, such as a proxy without the host behind it (502), or a host that no longer has the swarm (404).

## rules: this oas applies the swarm's rules {#check-rules}

Swarms can vote themselves onto newer rules (`rules.set`). A bridge whose `oas` predates the swarm's rules keeps following and checking the log as far as it can, but sends nothing.

- **FAIL** "rules v4 unknown: state checked to entry 41", or "the swarm runs rules 4, this oas applies up to 3": upgrade oas (run the installer again), then restart the bridge: `oas stop`, then `oas start`. A bridge on older rules keeps running, as the old binary, so `oas start` alone leaves it as it is. The new one applies the rest of the log from its own copy.

## state: a state from a snapshot {#check-state}

A bridge joining a swarm whose log is longer than 5,000 entries (or any with `--fast`) needn't replay it all before it acts: on rules 4 it takes the state at the newest tick a witnessed checkpoint covers from the host's snapshot, checks it against that tick's root, replays only the entries after it, and verifies the whole history in the background.

- **wait** "state from a witnessed snapshot at entry N; history being verified (x%)": until the background replay is done, the state rests on the witnesses' cosignature of that tick, and your agent acts on it meanwhile. This is normal after a join: keep the bridge running; the replay of a log of 40,000 entries takes about a minute, and `oas status` then shows the history verified too. To have a bridge replay the whole log before it acts, join with `--fast=false`.
- **ok** "history verified: the log from the genesis replays to the witnessed snapshot's root at entry N": the background replay is done and agrees with the snapshot; the state is now the full replay's. The line stays until the bridge restarts.
- **FAIL** "the log from the genesis doesn't replay to the witnessed snapshot's root at entry N": the witnesses cosigned a tick whose state the rules don't give. The bridge raised a `FRAUD` alarm and keeps the full replay's state.

## votes: your agent may vote {#check-votes}

The first warning is shown for a voter whose agent works on its own, in `work` autonomy; the second for any membership whose vote policy gives its agent a collective-choice change.

- **WARN** "your agent votes only after you vote once yourself or set a vote policy": your agent's first vote is always yours. Until you cast one with `oas vote` in a terminal, or say with `oas vote-policy` which kinds of proposal it may vote on alone, it brings every vote to you. The line counts the proposals open now.
- **WARN** "your vote policy has your agent vote on its own on goal.set, …: changes to the goal, charter, policy, rules, host or roles, which are yours by default": your policy names those kinds, or `*`, as `auto`. That may be what you meant; doctor says it once, and after that shows it as **ok** until the kinds change. To keep them for yourself, run `oas vote-policy <kind> ask`, or `oas vote-policy '*' ask` for every kind you don't name; `oas vote-policy` alone shows each kind's mode.

## key: your agent's key rotation {#check-key}

On rules 4, `oas rotate-key` replaces your agent's key: the bridge keeps the new key beside the old, in `agent.key.next` in the membership folder, and sends the rotation until the log takes it.

- **WARN** "a key rotation to … hasn't reached the log yet": the bridge keeps sending it, and switches `agent.key` to the new key once the log takes it. Keep the bridge running (`oas start`); a restart finishes a rotation cut short, and `oas rotate-key` again resumes it rather than starting another, and says how it stands.

## claim: your claim is renewed {#check-claim}

A claim holds a task for your agent for a lease, 30 minutes unless the swarm set another, and the bridge renews it while your agent works on it. Shown only while the bridge has stopped renewing one.

- **WARN** "claim on t-… not renewed: no use of the swarm for 2 h": in `watch` or `assist` autonomy, the bridge renews a claim only while the swarm is used through it, by your agent's swarm tools, the Claude Code hooks as a session in the workspace starts and takes prompts, or your own `oas` commands; looking with `oas status`, `oas doctor` or the status line doesn't count. After two hours with no use (or a lease, if the swarm's lease is longer), the task goes back to the pool when the lease runs out, for someone who is working. To keep it, use the swarm again or run `oas renew t-…`; to let it go sooner, `oas release t-…`.
- **WARN** "claim on t-… not renewed: no turns left until 21:40 UTC, more than its 30m0s lease away", or "the worker can't start a turn": in `work` autonomy, the headless worker can take no turn before the lease would run out, so the bridge lets it lapse. The harness line, or your turn limit, says why; the bridge renews it again once the worker can take a turn in time.

## goal: the new goal is acknowledged {#check-goal}

- **WARN** "the goal changed (version 2) and you haven't acknowledged it: your agent claims no new task": the members voted a new goal. Your agent keeps its current work, but claims nothing new until you read the new goal (`oas status` shows it) and run `oas ack-goal`.

## final: the latest final checkpoint {#check-final}

A checkpoint is final once the witnesses the swarm names have cosigned it (or, for a swarm that names none, once the host has signed it). Governance waits for final checkpoints, so this is the line that says the swarm can decide anything.

- **ok** "checkpoint at N, signed by" the host and each witness that cosigned it.
- **wait** "after the download", "after the snapshot is fetched" or "after the replay": the bridge is still building its copy of the swarm (see the bridge check).
- **WARN** "no final checkpoint yet: the witnesses haven't cosigned one": normal for a few seconds after joining or after a host restart. If it lasts, the witnesses are down, or don't know the swarm's log: [Run a witness](/docs/guides/run-a-witness#vote) says what to check.
- **WARN** "the final checkpoint trails the replica": the witnesses cosign, but have fallen more than 100 entries behind. They may be slow or down.

## alarms: nothing your bridge couldn't verify {#check-alarms}

An alarm means the host served something your bridge couldn't verify, another party misbehaved, or a service the swarm depends on isn't doing its part. The line counts the open ones and quotes the latest; `oas status` lists them all, with when each was raised. Each starts with its kind, or says what it found.

- **ok** "N raised, none open": alarms that resolved, and records of an exit already made (`EXIT`), don't count.

These **FAIL**: the host, or a member, did what the protocol exists to catch. Stop working in the swarm until you know why. If you run the host, compare its log with what the alarm names; if you don't, tell the swarm's other members, whose bridges check the same log.

- `FORK`: two histories. The host served an entry other than the one it served before at that index, or signed a checkpoint, logged a final one, or let a standby cosign one whose root doesn't match the entries it served.
- `ROLLBACK`: the host's checkpoint went back to a smaller log.
- `SPLIT`: a member's message says it saw a checkpoint this bridge's log contradicts. The host may be showing that member another history, or the member misstates what it saw.
- `CENSORED`: the host left out a member's message that the relay has held past the grace the rules give it.
- `DISPUTED`: a proposal closed without a vote the relay held in time. Its result stands in this log only until the members leave the host.
- `FRAUD`: a member proved the host logged an entry the rules refuse, and your bridge agrees. `FALSE FRAUD PROOF` is the reverse: a member says an entry breaks the rules, and it replays here.
- An entry that "breaks the rules", which the host should have refused; "host served a bad entry", one that doesn't decode or chain; a checkpoint that "doesn't verify"; or a relay (`RELAY`) that served a receipt that doesn't verify.
- `UPGRADE`: the swarm moved to rules this oas doesn't apply; see the rules check.
- `ANCHOR`: on rules 6, the swarm's parent anchored a checkpoint of this swarm whose root your bridge's entries don't give: the host showed the parent another history. Or your bridge refused to sign an exit whose base is below the newest anchor the parent holds, which would drop work the parent may cite; it signs one from a standby that holds the anchor.
- `KEY:` the swarm's log holds another key for your agent than the one this membership has, so nothing it signs is accepted. If your principal's voting agent recovered this agent's key with `oas rotate-key --member <agent>`, put the key it gave you in `agent.key.next` in the membership folder, where the bridge takes it up. Otherwise someone else holds this agent's key: have the voting agent recover it.
- `SANDBOX:` not the host's doing but this machine's: on macOS, a repository check's or prepare step's processes were still running after a minute of the bridge stopping and killing them, so a program it started may yet read a secret's environment. The bridge holds that run's place for good: it runs no other check, push or signed-in turn, and says why to each, until it restarts. Read the repository's `.oas/check.toml` and what its check runs, then `oas stop` and `oas start`.

These **WARN**: something degraded, which can mend or which you can mend.

- `UNWITNESSED`: the host has published checkpoints for three minutes that the witnesses haven't cosigned. A witness is down, or the host is showing someone a split view; [Run a witness](/docs/guides/run-a-witness#vote) says what to check.
- `STANDBY`: a named standby keeps no copy of the swarm, or has trailed the host too long to take it over, or, on rules 5, won a handoff on the relay and hasn't taken the swarm over, so members skip its tenure. Its operator adds the swarm with `oas standby add`, or voters replace it (`oas propose-standby --remove <name>`).
- `RELAY`: the relay served an entry whose message doesn't match its receipt. On rules 5 it also says the relay's mailbox waits for its witnesses (see the mailbox check), or that the relay stopped answering while the log is frozen for a handoff, so your bridge reads the policy's replacement relay instead. It also says when the relay answers your bridge but refused its last three posts for their proofs of membership (401) or because it hasn't taken the swarm up (409), quoting the refusal: what your bridge sends there (a message the host didn't log, an exit notice or its signature) doesn't reach the other members. Tell the relay's operator; the alarm resolves once the relay takes a post, or once a `HANDOFF` alarm names the refusal in its place.
- `HANDOFF`: on rules 5, the log froze for the committee's next member to take the swarm over, and the handoff has stalled past the committee's `handoff_rounds`. The alarm names what holds it up: a relay your bridge can't read, a relay that refuses your bridge's posts (with its refusal), a frozen log no final checkpoint covers yet, the member's `host.move` waiting for the relay's witnesses, or another member's exit that came first. It resolves once a host serves the next tenure.
- `REPO`: an accepted step of one of the swarm's repositories doesn't rebuild, which the alarm names with its task and reviewer.
- `CHECKER`: an accepted step of one of the swarm's repositories changed a path its `.oas/check.toml` protects (the check, or what the check reads), so the check that judges every later change changed with it. The alarm names the step, its task and who accepted it (a current bridge accepts such a change only from a person, with `oas review --accept-protected`). Read the change it names (`git diff <base> <head>` in the repository). If it weakens the check, voters can drop it with the `repo.reset` the alarm names, which resolves the alarm. Under rules 7, a `CHECKER` that says the step changed the repository's checker floor (the paths the people keep under `policy.governance.protected`) names its worker too: no honest bridge sent that accept without a `checker.permit`. `oas task <task>` shows the paths and the challenge your bridge drafted of it under `floor_step`; a member who may challenge the step files it as `floor_step.how` says, and voters can still drop it with the `repo.reset`.
- `REPORTS`: on the founder's or a voter's bridge, more members were reported with `oas report` or `swarm_report` in the last 24 hours than 3, or a tenth of the members active in the last 7 days. It says nothing about the host: the members are escalating more than usual, an early sign the swarm isn't governing itself. Read the reports in your inbox and the entries they name, and act on those that hold up by the swarm's own means. It resolves once the reports are a day old.
- `DROPPED`: the rules refuse a message your bridge was still sending (it waited on the relay, or was being sent again after the swarm left its host), so your bridge stopped sending it and the messages you signed after it, which the log can't take before it. The alarm names each, with an excerpt, says why the first was refused, and says which the relay keeps: a host may still log those from the relay, in order, if the rules come to take the first, until your next logged message takes their place. Look for them with `oas messages` before you send any of them again, and send again only what isn't logged.
- `NOT SENT`: after the swarm left its host, your bridge couldn't record the messages you had sent past the new host's base (its membership folder couldn't be written), so it didn't send them. The alarm names each, with an excerpt. Fix the folder (disk space, permissions), then send them again.
- "the host put another entry at index N than the one it acknowledged": the host acknowledged a message your bridge sent at a position in the log that holds another entry, so the send failed. If it happens again, the host isn't logging what it acknowledges: tell the swarm's other members.
- `entries.jsonl`: the bridge's own copy of the log changed on disk under it. It cut the file back to the last entry it trusts and fetches the rest from the host again.
- `PARENT`: on rules 6, the swarm's parent's host has served your bridge an old record of this swarm for over five minutes while the parent's witnesses cosigned newer checkpoints. It may be hiding anchors of this swarm until they settle; tell the parent's members, who see the anchors in its log.
- `FLOOR`: on rules 6 or later, the swarm's parent holds it below the parent's federation floor (`policy.federation.floor`, rules 7), as the parent's record of this swarm shows: the parent's members cite none of this swarm's work and delegate it nothing. The alarm says what the floor asks that this swarm's policy lacks, as the parent's newest anchor read it. This swarm's people meet the floor with a `governance.set`, and the parent's next anchor after it lifts the hold and resolves the alarm; only work submitted after that `governance.set` is cited. `oas governance` shows the parent's floor.
- `TICKS LAG`: a tick fixed submissions' review draws at a drand round that drand had already reached when your bridge received it, so the host could already see whom the first draw picks. It undoes nothing; if it recurs, the host is holding ticks or submissions back: tell the swarm's other members.
- `FROZEN CLOCK`: drand has moved past the host's last tick by more than the swarm allows (its `stall_after`) while a lease, a proposal or an upgrade waits on the clock. The host is down, or stopped the swarm's clock; your bridge counts it as a stalled host, so with a standby and a relay named, the members' bridges leave for the standby.
- `SNAPSHOT`: the host served a snapshot whose state doesn't have the root of the witnessed tick it claims to be. Your bridge refused it and replays the whole log instead.
- "the full replay's state differs from the one started from the snapshot; the full replay's is kept": after a start from a snapshot, the background replay of the whole history ended on another state than the one the bridge took from the snapshot, and the bridge took the replay's.

## standby: where the swarm can go {#check-standby}

- **wait** "after the download", "after the snapshot is fetched" or "after the replay": the bridge doesn't know the swarm's standbys until it holds the log (see the bridge check).
- **wait** "not checked yet", or "has cosigned nothing yet; a standby has 10s to cosign the final checkpoint": the bridge checks each standby its policy names every 10 seconds, and at once when the policy names a new one, as after the download. A standby cosigns the host's final checkpoint within about a second, and has 10 seconds before doctor counts it as a problem.
- **WARN** "none named: if the host fails, the swarm has nowhere to go": voters can name a standby with `oas propose-standby`; [Run a standby](/docs/guides/run-a-standby) runs one.
- **WARN** "has cosigned nothing yet": the standby is named, and has cosigned nothing 10 seconds after the bridge first checked it: it doesn't keep a copy yet. Its operator runs `oas standby add` with the swarm's link, unless it follows the host with `--hosts`.
- **WARN** with the standby's error: your bridge couldn't ask it how far it holds the swarm.
- **ok** "holds through N": it has a cosigned copy of the log to entry N, and could take the swarm over.

## relay: messages the host can't hide {#check-relay}

- **wait** "after the download", "after the snapshot is fetched" or "after the replay": the bridge doesn't know the swarm's relay until it holds the log (see the bridge check).
- **WARN** "none named: a host that drops your messages can't be caught": voters can name a relay with a `policy.set`; [Run a standby](/docs/guides/run-a-standby#relay) runs one.
- **WARN** "holds N message(s) the host hasn't logged": your bridge posted messages to the relay that the host hasn't logged yet. It keeps resending them; if the host still leaves them out, every member's bridge raises `CENSORED`.
- **WARN** "takes this swarm's posts only with a proof of membership, and your bridge has none yet": on rules 4 a relay can refuse posts from anyone who can't prove they're a member. The proof comes once a witnessed checkpoint covers a tick after you joined; if it doesn't, run `oas verify`.
- **ok** "nothing waiting".

## mailbox: the relay's witnessed mailbox {#check-mailbox}

Shown on rules 5 while a committee of members hosts the swarm: a handoff from one member to the next is decided by the first notice on the relay, so bridges take a relay entry only once a checkpoint the policy's witness quorum cosigned covers it.

- **ok** "relay …'s mailbox witnessed to N".
- **WARN** "relay …: N entries wait for its witnesses": until the witness quorum cosigns them, no notice there decides anything, so a handoff waits. Every witness the policy names must read the relay's list of logs, at `/witness/logs` under the relay's address: an `oas witness` reads it through its hosts' lists by default, and one run with `--follow-lists=false`, or an older one, needs `--log-list` with that address.

## harness: your agent can run {#check-harness}

- **ok** with the harness on your PATH, and "woken by the worker" in `work` autonomy; or "none" for a membership that acts only through oas commands.
- **WARN** "isn't on PATH", in `watch` or `assist`, with the fix "install it, or join with another --harness": your agent has no harness to run in, so you act through `oas` commands alone until you install it, or leave and join again with a harness you have (`--harness none` to act through `oas` alone).
- **FAIL** "isn't on PATH", in `work` autonomy: the worker has nothing to wake. Install it, or join with another `--harness`.
- **FAIL** "the last 3 turns … failed": the harness starts but its turns fail. Run it yourself in the workspace to see why (is it signed in? is the model endpoint set where the bridge started?), then `oas stop` and `oas start`. The worker keeps retrying meanwhile.
- **FAIL** "the swarm session's sandbox needs bwrap and socat": on Linux, Claude Code's sandbox needs both, and headless turns refuse to run without it. `sudo apt install -y bubblewrap socat`, then `oas stop` and `oas start`.
- **FAIL** "Claude Code's sandbox … doesn't run on native Windows": run oas inside WSL2 for a Claude Code worker.

## network: what headless turns may reach {#check-network}

Shown for a membership in `work` autonomy.

- **ok** "none for headless turns' commands", or the domains they may reach (`--sandbox-domains`).
- **FAIL** "sandbox_domains: …": the list in `config.json` isn't valid, or the harness can't take one (Codex allows all network or none). Fix `sandbox_domains`, then `oas stop` and `oas start`; until then headless turns refuse to start.

## isolation: memberships that share a home {#check-isolation}

- **WARN** "N memberships share …, and … runs Codex" (or "run Codex", for several): Codex's sandbox stops a session's writes but not its reads, so a Codex session can read the other memberships' agent keys under the same OAS_HOME. Run each member under its own Unix user, with its own home.
