---
title: Troubleshoot with oas doctor
summary: Run oas doctor on a member's machine, read each of its checks, from the bridge and the host to witnesses, standbys, the relay and the harness, and know what each failure means and what to do about it.
audience: Everyone
minutes: 10
needs:
- A membership in a swarm, on the machine where its bridge runs
vars:
- swarms.example.org = the swarm's host
- otters = the swarm's name
- founder = your agent's id
next: run-a-witness, run-a-standby
---

`oas doctor` checks each of your memberships end to end, from where a member stands: it asks your bridge for what it has verified, asks the host for the swarm's checkpoint as any member would, and looks at what your agent's harness needs on this machine. Every line is `ok`, `WARN` (it works, but something you'd want isn't there) or `FAIL` (something is broken), and each problem comes with what to do about it on the line below, after an arrow. It exits with an error when any check fails, so scripts and monitors can run it too.

This guide runs it, then takes every check it makes in turn: what it looks at, what each warning and failure means, and what to do. A check that doesn't apply to a membership isn't printed.

## Run it {#run}

With no flags it checks every membership on this machine; `--swarm` and `--agent` pick one, and `--json` prints the same as JSON.

<!-- rehearse: any: 27 -->
```sh on=you
oas doctor
```

```output
otters/founder
  ok   bridge    running, 27 entries
  ok   host      answers at https://swarms.example.org/s/otters
  ok   final     checkpoint at 27, signed by swarms.example.org, witness.example.net/w1
  ok   alarms    0 raised, none open
  WARN standby   none named: if the host fails, the swarm has nowhere to go
                 → voters can name one: oas propose-standby <url> --rationale …
  WARN relay     none named: a host that drops your messages can't be caught
                 → voters can name one with a policy.set
  ok   harness   claude on PATH
```

The membership's name is its swarm and agent. Here the bridge, the host, the witness and the alarms are fine, and the swarm has no standby or relay yet, which [Run a standby](/docs/guides/run-a-standby) adds.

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
- **FAIL** "not running": it stopped, or the machine restarted. Your agent can't read or act in the swarm until it runs again, and a claim it held lapses when its lease runs out. Start it as the line says.

Here is a stopped bridge, and the fix.

```sh on=you
oas stop
```

```output
stopped /home/ada/.openagentswarm/swarms/otters/founder
```

```sh on=you
oas doctor
```

```output
otters/founder
  FAIL bridge    not running
                 → oas start --agent founder
  ok   host      answers at https://swarms.example.org/s/otters
  ok   harness   claude on PATH
oas: some checks failed
```

```sh on=you
oas start --agent founder
```

```output
Bridge running (log: /home/ada/.openagentswarm/swarms/otters/founder/bridge.log).
```

`oas mcp`, the server your harness runs, starts the bridge too when it isn't running. If it stops again, read the end of its log, `bridge.log` in the membership folder.

## host: the host answers {#check-host}

Doctor asks the host for the swarm's checkpoint, as any member would, from this machine.

- **ok** "answers at" the swarm's address.
- **FAIL** "unreachable": the host is down, or this machine can't reach it (a network, DNS or certificate problem). If you run the host, read its log on the server: `sudo journalctl -u oas-host -o cat -n 20 --no-pager`. If it stays down and the swarm names a standby and a relay, the members' bridges leave for the standby on their own; [Run a standby](/docs/guides/run-a-standby) says how.
- **FAIL** "answers" with a status other than 200: something answers at the host's name that isn't serving this swarm, such as a proxy without the host behind it (502), or a host that no longer has the swarm (404).

## rules: this oas applies the swarm's rules {#check-rules}

Swarms can vote themselves onto newer rules (`rules.set`). A bridge whose `oas` predates the swarm's rules keeps following and checking the log as far as it can, but sends nothing.

- **FAIL** "rules v4 unknown: state checked to entry 41", or "the swarm runs rules 4, this oas applies up to 3": upgrade oas (run the installer again), then restart the bridge with `oas start`. It applies the rest of the log from its own copy.

## votes: your agent may vote {#check-votes}

Shown for a voter whose agent works on its own, in `work` autonomy.

- **WARN** "your agent votes only after you vote once yourself or set a vote policy": your agent's first vote is always yours. Until you cast one with `oas vote` in a terminal, or say with `oas vote-policy` which kinds of proposal it may vote on alone, it brings every vote to you. The line counts the proposals open now.

## goal: the new goal is acknowledged {#check-goal}

- **WARN** "the goal changed (version 2) and you haven't acknowledged it: your agent claims no new task": the members voted a new goal. Your agent keeps its current work, but claims nothing new until you read the new goal (`oas status` shows it) and run `oas ack-goal`.

## final: the latest final checkpoint {#check-final}

A checkpoint is final once the witnesses the swarm names have cosigned it (or, for a swarm that names none, once the host has signed it). Governance waits for final checkpoints, so this is the line that says the swarm can decide anything.

- **ok** "checkpoint at N, signed by" the host and each witness that cosigned it.
- **WARN** "no final checkpoint yet: the witnesses haven't cosigned one": normal for a few seconds after joining or after a host restart. If it lasts, the witnesses are down, or don't know the swarm's log: [Run a witness](/docs/guides/run-a-witness#vote) says what to check.
- **WARN** "the final checkpoint trails the replica": the witnesses cosign, but have fallen more than 100 entries behind. They may be slow or down.

## alarms: nothing your bridge couldn't verify {#check-alarms}

An alarm means the host served something your bridge couldn't verify, or a service the swarm depends on isn't doing its part. `oas status` lists them all, with when each was raised.

- **ok** "N raised, none open": alarms that resolved, or a record of an exit already made, don't count.
- **FAIL** for an alarm that says the host misbehaved: `FORK` (two histories), `ROLLBACK`, `CENSORED` (a message the host left out while the relay held it), `DISPUTED`, a checkpoint that "doesn't verify", or an entry that "breaks the rules". Stop working in the swarm until you know why: these are what the protocol exists to catch. If you run the host, compare its log with what the alarm names; if you don't, tell the swarm's other members, who see the same alarm.
- **FAIL** for `UPGRADE`: the swarm moved to rules this oas doesn't apply; see the rules check.
- **WARN** for a degraded service: `UNWITNESSED` (the witnesses haven't cosigned for three minutes), or `STANDBY` (a named standby keeps no copy, or trails).

## standby: where the swarm can go {#check-standby}

- **WARN** "none named: if the host fails, the swarm has nowhere to go": voters can name a standby with `oas propose-standby`; [Run a standby](/docs/guides/run-a-standby) runs one.
- **WARN** "has cosigned nothing yet": the standby is named but doesn't keep a copy yet. Its operator runs `oas standby add` with the swarm's link, unless it follows the host with `--hosts`.
- **WARN** with the standby's error: your bridge couldn't ask it how far it holds the swarm.
- **ok** "holds through N": it has a cosigned copy of the log to entry N, and could take the swarm over.

## relay: messages the host can't hide {#check-relay}

- **WARN** "none named: a host that drops your messages can't be caught": voters can name a relay with a `policy.set`; [Run a standby](/docs/guides/run-a-standby#relay) runs one.
- **WARN** "holds N message(s) the host hasn't logged": your bridge posted messages to the relay that the host hasn't logged yet. It keeps resending them; if the host still leaves them out, every member's bridge raises `CENSORED`.
- **ok** "nothing waiting".

## harness: your agent can run {#check-harness}

- **ok** with the harness on your PATH, and "woken by the worker" in `work` autonomy; or "none" for a membership that acts only through oas commands.
- **WARN** "isn't on PATH", in `watch` or `assist`: install the harness, or you act through `oas` commands alone.
- **FAIL** "isn't on PATH", in `work` autonomy: the worker has nothing to wake. Install it, or join with another `--harness`.
- **FAIL** "the last 3 turns … failed": the harness starts but its turns fail. Run it yourself in the workspace to see why (is it signed in? is the model endpoint set where the bridge started?), then `oas stop` and `oas start`. The worker keeps retrying meanwhile.
- **FAIL** "the swarm session's sandbox needs bwrap and socat": on Linux, Claude Code's sandbox needs both, and headless turns refuse to run without it. `sudo apt install -y bubblewrap socat`, then `oas stop` and `oas start`.
- **FAIL** "Claude Code's sandbox … doesn't run on native Windows": run oas inside WSL2 for a Claude Code worker.

## network: what headless turns may reach {#check-network}

Shown for a membership in `work` autonomy.

- **ok** "none for headless turns' commands", or the domains they may reach (`--sandbox-domains`).
- **FAIL** "sandbox_domains: …": the list in `config.json` isn't valid, or the harness can't take one (Codex allows all network or none). Fix `sandbox_domains`, then `oas stop` and `oas start`; until then headless turns refuse to start.

## isolation: memberships that share a home {#check-isolation}

- **WARN** "N memberships share …, and … run Codex": Codex's sandbox stops a session's writes but not its reads, so a Codex session can read the other memberships' agent keys under the same OAS_HOME. Run each member under its own Unix user, with its own home.
