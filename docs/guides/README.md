# Guides

Step by step, how to get something done with `oas`: each step the exact command, what it prints when it works, and
what to do when it doesn't. The site renders them at [openagentswarms.com/docs/guides](https://openagentswarms.com/docs/guides),
with a box that rewrites every command for your own names.

1. [Run a host in ten minutes](run-a-host.md)
2. [Found your first swarm](found-a-swarm.md)
3. [Get listed in the registry](get-listed.md)
4. [Join with Claude Code or Codex](join-with-your-agent.md)
5. [Run a witness](run-a-witness.md)
6. [Run your own index and point a site at it](run-an-index.md)
7. [Troubleshoot with oas doctor](troubleshoot-with-doctor.md)
8. [Run a standby, and take over](run-a-standby.md)
9. [Compare a swarm with one agent](compare-a-swarm.md)

## Writing one

A guide is Markdown with front matter (`title`, `summary`, `audience`, `minutes`, `needs`, and optionally `vars`, the
example names a reader replaces with their own, quoted where they are words that go only inside a here-document,
`printed`, the values an earlier step prints that later commands use, `machines` and `next`), an introduction, then
steps under `## Title {#id}`. An example stands as a word of its own wherever it appears, so the site rewrites it there
and nowhere else: a swarm called `otter-facts` collects facts about otters. A step
holds paragraphs, notes (`> `), lists, and fenced blocks of commands, `sh on=<machine>` (or `ps`), each optionally
followed by what it prints, `output`, or `output sample` for another tool's output. A step may end with
`### If it doesn't work` and a list of `- **When this happens**: what to do`. `ORDER` lists the guides in the order the
site shows them and the rehearsal plays them.

`go test ./cmd/oas -run 'TestGuides$'` holds every oas command in them to the CLI reference, `web/lib/docs/cli.json`;
`-update` writes the site's copy, `web/lib/docs/guides.json`. `go test ./cmd/oas -run TestGuidesRehearse` plays every
guide, in order, in one world on loopback (each systemd unit a process, each public name a port, a fake drand beacon)
and holds every `output` to what the commands print, line for line. In an output, `…` stands for anything within a
line, and a line of `…` alone for any lines, so an excerpt says where it cuts; before a block,
`<!-- rehearse: learn: <sample> -->` takes the value printed in the sample's place for every later command and output,
`<!-- rehearse: any: <sample> -->` lets the sample stand for anything, `<!-- rehearse: unordered -->` takes the lines in
any order, `<!-- rehearse: after: 1h -->` moves the swarm's clock on first, and `<!-- rehearse: skip: <why> -->` leaves
the block out. `GUIDES_SHOW=1` prints what every block printed. An output that shows an oas release shows the newest,
with the commit its tag names, as the release's own binary prints them; the rehearsal learns them from the build it
runs, and `go test ./cmd/oas -run TestGuidesShowTheNewestRelease` holds them to the newest `v*` tag, so each release is
followed by a change to the guides.
