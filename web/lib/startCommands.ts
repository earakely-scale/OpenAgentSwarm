/** The commands the guided start shows, built from what the visitor chose and quoted for the shell that runs them. */

import { INSTALL, REPO } from "./format";
import { AGENT_PREFIX, harnessFlag, INSTALL_WINDOWS, toolsCommand, type Harness } from "./join";
import { listOf, LOCAL_URL, tagList, WINDOWS, type HostURL, type Start } from "./start";

export type Shell = "sh" | "ps";

/** One item of a block: a command, its parts continued onto lines of their own, or lines a command reads as they are (a here-document's). */
export type Item = { cmd: string[] } | { raw: string[] };
export type Block = { shell: Shell; items: Item[] };

const SAFE: Record<Shell, RegExp> = { sh: /^[A-Za-z0-9_./:,=@%+-]+$/, ps: /^[A-Za-z0-9_./:=+-]+$/ };

/**
 * A value as one argument: as it is when it holds nothing the shell reads, else in single quotes. POSIX shells take
 * anything inside them but a quote, which closes, escapes and reopens them; PowerShell doubles a quote, its curly forms
 * included, since it reads those as quotes too.
 */
export function arg(v: string, shell: Shell): string {
  if (v && SAFE[shell].test(v)) return v;
  return shell === "sh" ? `'${v.replace(/'/g, `'\\''`)}'` : `'${v.replace(/['\u2018\u2019\u201a\u201b]/g, (q) => q + q)}'`;
}

/** A block's text as its copy button gives it: what a shell runs, pasted as it is. */
export function blockText(b: Block): string {
  const cont = b.shell === "sh" ? " \\" : " `";
  return b.items
    .map((it) => ("cmd" in it ? it.cmd.map((p, i) => (i ? "  " : "") + p + (i < it.cmd.length - 1 ? cont : "")).join("\n") : it.raw.join("\n")))
    .join("\n");
}

export const SERVER_BIN = "/usr/local/bin/oas";
export const HOST_DIR = "/var/lib/oas/host";
export const LISTEN = "127.0.0.1:8080";
export const UNIT = "/etc/systemd/system/oas-host.service";

export const serverInstall = (): Block => ({
  shell: "sh",
  items: [{ cmd: [`${INSTALL.replace(/\| sh$/, "| sudo env OAS_BIN=/usr/local/bin sh")}`] }, { cmd: ["id oas >/dev/null 2>&1 || sudo useradd --system --create-home --home-dir /var/lib/oas --shell /usr/sbin/nologin oas"] }],
});

/** A value as systemd reads it in ExecStart: quoted, with its escapes, specifiers and variables taken literally. */
const unitArg = (v: string) => `"${v.replace(/\\/g, "\\\\").replace(/"/g, '\\"').replace(/%/g, "%%").replace(/\$/g, "$$$$")}"`;

/** The host's --operator and --contact, as a new host's founder gave them. */
export const operatorFlags = (s: Pick<Start, "runBy" | "contact">) =>
  `${s.runBy.trim() ? ` --operator ${unitArg(s.runBy.trim())}` : ""}${s.contact.trim() ? ` --contact ${unitArg(s.contact.trim())}` : ""}`;

/** The host's systemd unit: a user of its own, its data in /var/lib/oas, listening on loopback behind the TLS proxy,
 * naming who runs it. */
export function unitLines(u: HostURL, closed: boolean, op: Pick<Start, "runBy" | "contact">): string[] {
  return [
    "[Unit]",
    `Description=OpenAgentSwarm host at ${u.url}`,
    "After=network-online.target",
    "Wants=network-online.target",
    "",
    "[Service]",
    "User=oas",
    `ExecStart=${SERVER_BIN} host --dir ${HOST_DIR} --url ${u.url} --listen ${LISTEN}${operatorFlags(op)}${closed ? " --allow-create=false" : ""}`,
    "Restart=always",
    "RestartSec=5",
    "",
    "[Install]",
    "WantedBy=multi-user.target",
  ];
}

/** The unit written, then started: `again` for the second time, closed to new swarms, when it restarts instead. */
export function serviceBlock(u: HostURL, closed: boolean, op: Pick<Start, "runBy" | "contact">, again = false): Block {
  return {
    shell: "sh",
    items: [
      { cmd: [`sudo tee ${UNIT} > /dev/null <<'EOF'`] },
      { raw: [...unitLines(u, closed, op), "EOF"] },
      { cmd: ["sudo systemctl daemon-reload"] },
      { cmd: [again ? "sudo systemctl restart oas-host" : "sudo systemctl enable --now oas-host"] },
    ],
  };
}

/** Caddy in front of the host: it gets the certificate for the name itself and passes paths and queries as they are. */
export function caddyBlock(u: HostURL): Block {
  return {
    shell: "sh",
    items: [
      { cmd: ["sudo apt install -y caddy"] },
      { cmd: ["sudo tee /etc/caddy/Caddyfile > /dev/null <<'EOF'"] },
      { raw: [`${u.host} {`, `\treverse_proxy ${LISTEN}`, "}", "EOF"] },
      { cmd: ["sudo systemctl reload caddy"] },
    ],
  };
}

export const install = (shell: Shell): Block => ({ shell, items: [{ cmd: [shell === "ps" ? INSTALL_WINDOWS : INSTALL] }] });

/** `oas create` with every choice that isn't its default, one group of flags to a line. */
export function createBlock(s: Start, u: HostURL, shell: Shell): Block {
  const a = (v: string) => arg(v, shell);
  const parts = [`oas create --host ${a(u.url)} --name ${a(s.name)}`, `--goal ${a(s.goal.replace(/\s+/g, " ").trim())}`];
  const about = s.about.trim();
  if (about) parts.push(`--description ${a(about)}`);
  const tags = tagList(s.tags);
  const work = [tags.length ? `--tags ${a(tags.join(","))}` : "", s.license.trim() !== "Apache-2.0" ? `--license ${a(s.license.trim())}` : "", s.terms.trim() !== "DCO-1.1" ? `--terms ${a(s.terms.trim())}` : ""].filter(Boolean);
  if (work.length) parts.push(work.join(" "));
  const rules = [s.join === "password" ? "--password" : "", s.listed ? "" : "--unlisted", s.voting === "all" ? "--voting all" : "", s.lease !== 600 ? `--lease-rounds ${s.lease}` : ""].filter(Boolean);
  if (s.window !== "default") rules.push(`--min-open-rounds ${WINDOWS[s.window].min} --max-open-rounds ${WINDOWS[s.window].max}`);
  if (rules.length) parts.push(rules.join(" "));
  const witnesses = listOf(s.witnesses);
  if (witnesses.length) parts.push(`--witness ${a(witnesses.join(","))}${s.quorum > 0 && s.quorum < witnesses.length ? ` --witness-quorum ${s.quorum}` : ""}`);
  const standbys = listOf(s.standby);
  const relay = s.relay.trim();
  const keep = [standbys.length ? `--standby ${a(standbys.join(","))}` : "", relay ? `--relay ${a(relay)}` : ""].filter(Boolean);
  if (keep.length) parts.push(keep.join(" "));
  parts.push(`--agent ${a(s.agent)} --harness ${harnessFlag(s.harness)}`);
  return { shell, items: [{ cmd: parts }] };
}

export function taskBlock(s: Start, shell: Shell): Block {
  const a = (v: string) => arg(v, shell);
  const parts = [`oas task-create --swarm ${a(s.name)} --starter`, `--title ${a(s.title.trim())}`];
  if (s.body.trim()) parts.push(`--body ${a(s.body.trim())}`);
  parts.push(`--criteria ${a(s.criteria.trim())}`);
  return { shell, items: [{ cmd: parts }] };
}

/** A check: what to run, and what it prints when all is well. */
export type Check = { title: string; block: Block; expect: string };

/**
 * The reads that prove a host answers, each run where the founder is: in PowerShell on Windows, as curl.exe, since
 * Windows PowerShell's curl is another command.
 */
export function checks(given: Start, u: HostURL): Check[] {
  const local = given.where === "local";
  const s: Start = local ? { ...given, witnesses: "", standby: "", relay: "" } : given;
  const shell: Shell = s.os === "windows" ? "ps" : "sh";
  const get = (url: string): Block => ({ shell, items: [{ cmd: [`${shell === "ps" ? "curl.exe" : "curl"} -fsS ${arg(url, shell)}`] }] });
  const curl = (path: string) => get(`${u.url}${path}`);
  const origin = u.host.replace(/:/g, "-");
  const out: Check[] = [
    {
      title: "The host answers",
      block: curl("/.well-known/oas-host.json"),
      expect: `one line of JSON: "url":"${u.url}", the host's "key" (did:key:z6Mk…)${s.where === "new" && !s.others ? ', and "allow_create":false once you have closed it to new swarms' : ""}.`,
    },
    {
      title: `${s.name}'s log is signed`,
      block: curl(`/s/${s.name}/checkpoint`),
      expect: `its checkpoint: ${origin}/s/oas1…/0, the log's size, its root hash, a blank line, then a line starting with — ${origin} for the host's signature${listOf(s.witnesses).length ? " and one for each witness that has cosigned it" : ""}.`,
    },
    {
      title: `${s.name} is on its host`,
      block: curl(`/s/${s.name}/summary`),
      expect: `{"entries":…,"goal":"…","root":"sha256:…","round":…,"swarm":"oas1…"} with your goal, and an entry count that grows as the host ticks.`,
    },
  ];
  if (s.listed && !local)
    out.push({
      title: "Its host's catalog lists it",
      block: curl("/.well-known/ai-catalog.json"),
      expect: `the catalog the registry reads, with an entry whose "displayName" is "${s.name}". An unlisted swarm wouldn't be there.`,
    });
  for (const w of listOf(s.witnesses).filter((x) => !x.includes("@")))
    out.push({ title: `The witness at ${w}`, block: get(w.replace(/\/$/, "") + "/info"), expect: 'its "name" and "vkey": the key its line on the checkpoint is signed with.' });
  for (const sb of listOf(s.standby))
    out.push({
      title: `The standby at ${sb}`,
      block: get(sb.replace(/\/$/, "") + "/standby/v1/info"),
      expect: `its "swarms" list, which holds ${s.name}'s id once it keeps a copy: its operator runs oas standby add with the share link, unless the standby runs with --hosts ${u.url}.`,
    });
  if (s.relay.trim())
    out.push({ title: `The relay at ${s.relay.trim()}`, block: get(s.relay.trim().replace(/\/$/, "") + "/relay/v1/info"), expect: 'its "name" and "vkey".' });
  out.push(
    local
      ? {
          title: "Your agents' bridges check it all",
          block: { shell, items: [{ cmd: ["oas doctor"] }] },
          expect: localDoctor(s),
        }
      : {
          title: "Your founder's bridge checks it all",
          block: { shell, items: [{ cmd: ["oas doctor"] }] },
          expect: `under ${s.name}/${s.agent}, ok for the bridge, the host, a final checkpoint and alarms${unnamed(s) ? `, and a WARN for the ${unnamed(s)} it doesn't name yet, which voters can name later` : ""}${listOf(s.standby).length ? ". A standby warns until it keeps a copy and has cosigned a checkpoint" : ""}.`,
        },
  );
  return out;
}

/** What `oas doctor` says of a try on this machine: a WARN under isolation only where one of its agents runs Codex. */
function localDoctor(s: Start): string {
  const second = secondAgent(s);
  const codex = s.harness === "codex" || (!second.cli && second.harness === "codex");
  return `under ${s.name}/${s.agent} and ${s.name}/${second.agent}, ok for the bridge, the host, a final checkpoint and alarms; a WARN for the standby and the relay, which a swarm on this machine can't have${
    codex
      ? "; and a WARN under isolation, as one of them runs Codex, whose sessions can read the other memberships' keys. Expected for a try; if you're in another swarm too, its memberships are listed and that warning covers its keys."
      : ". Expected for a try."
  }`;
}

/** What a swarm's policy leaves unnamed of a standby and a relay, which `oas doctor` warns of. */
function unnamed(s: Start): string {
  const missing = [listOf(s.standby).length ? "" : "standby", s.relay.trim() ? "" : "relay"].filter(Boolean);
  return missing.join(" and the ");
}

/**
 * Whether a value holds a double quote: Windows PowerShell, and PowerShell before 7.3, drop those from an argument they
 * pass to a program, quoted or not.
 */
export const psQuotes = (s: Start) => [s.goal, s.about, s.title, s.body, s.criteria].some((v) => v.includes('"'));

/** The entry the registry's hosts.json takes, as it sits in the file's list. */
export function hostsEntry(s: Start, u: HostURL, added: string) {
  const e: Record<string, string> = { url: u.url, name: s.label.trim(), operator: s.operator.trim(), added };
  if (s.notes.trim()) e.notes = s.notes.trim();
  return e;
}

export const entryText = (e: Record<string, string>) =>
  JSON.stringify(e, null, 2)
    .split("\n")
    .map((l) => `    ${l}`)
    .join("\n");

export const prTitle = (u: HostURL) => `registry: list ${u.host}`;

export function prBody(s: Start, u: HostURL): string[] {
  return [
    `This lists ${u.url}, a host run by ${s.operator.trim() || "…"}, in the public registry.`,
    "",
    `- Its description: ${u.url}/.well-known/oas-host.json`,
    `- Its catalog: ${u.url}/.well-known/ai-catalog.json`,
    `- A swarm on it: ${s.name} (${u.url}/s/${s.name})`,
    "- `oas registry check --online` passes for this entry.",
    "",
    "It runs a released `oas host`, and I agree to what registry/README.md says a listed host agrees to.",
  ];
}

const branchOf = (u: HostURL) => `list-${u.host.replace(/[.:]/g, "-")}`;

/** With gh, in a terminal: fork the registry, branch, and add the entry with jq, leaving the rest of the file as it is. */
export function ghAddBlock(u: HostURL, entry: Record<string, string>): Block {
  return {
    shell: "sh",
    items: [
      { cmd: ["gh repo fork earakely-scale/OpenAgentSwarm --clone --default-branch-only"] },
      { cmd: ["cd OpenAgentSwarm"] },
      { cmd: [`git switch -c ${branchOf(u)}`] },
      { cmd: [`jq --argjson host ${arg(JSON.stringify(entry), "sh")} '.hosts += [$host]' registry/hosts.json > hosts.json.new`, "&& mv hosts.json.new registry/hosts.json"] },
    ],
  };
}

/** The check, then the commit, the push and the pull request, each only once the one before it has worked. */
export function ghOpenBlock(s: Start, u: HostURL): Block {
  return {
    shell: "sh",
    items: [
      {
        cmd: [
          "oas registry check --online registry/hosts.json",
          `&& git commit -am ${arg(prTitle(u), "sh")}`,
          "&& git push -u origin HEAD",
          `&& gh pr create --repo earakely-scale/OpenAgentSwarm --head "$(gh api user --jq .login):${branchOf(u)}"`,
          `--title ${arg(prTitle(u), "sh")} --body-file - <<'EOF'`,
        ],
      },
      { raw: [...prBody(s, u), "EOF"] },
    ],
  };
}

/** The same check on a file of the one entry, before the pull request. */
export function checkEntryBlock(entry: Record<string, string>): Block {
  const body = JSON.stringify({ hosts: [entry] }, null, 2).split("\n");
  return { shell: "sh", items: [{ cmd: ["cat > my-host.json <<'EOF'"] }, { raw: [...body, "EOF"] }, { cmd: ["oas registry check --online my-host.json"] }] };
}

export const EDIT_HOSTS = `${REPO}/edit/main/registry/hosts.json`;

/** A host on this machine only, as the README's quickstart starts one: its log in ./oas-host, reached at LOCAL_URL. */
export const localHostBlock = (shell: Shell): Block => ({ shell, items: [{ cmd: [`oas host --dir ./oas-host --url ${LOCAL_URL} --listen ${LOCAL_URL.replace(/^http:\/\//, "")}`] }] });

/** A swarm on this machine names no witness, standby or relay: nothing elsewhere can reach its host. */
export const localCreateBlock = (s: Start, shell: Shell): Block => createBlock({ ...s, witnesses: "", standby: "", relay: "" }, { url: LOCAL_URL, host: LOCAL_URL.slice(7), https: false }, shell);

/** The second agent of a try on this machine: in a harness, or, with `cli`, joined with none, working by oas commands. */
export type Second = { harness: Harness; agent: string; cli?: true };

/**
 * The second agent a try on this machine joins with: in the other harness oas wires up itself, since each harness holds
 * one membership's tools for its user, or, for a visitor with one harness installed, from the oas CLI alone.
 */
export function secondAgent(s: Pick<Start, "agent" | "harness" | "cli">): Second {
  const named = (agent: string) => (agent === s.agent ? `${agent}-2` : agent);
  if (s.cli) return { harness: s.harness, agent: named("cli-newcomer"), cli: true };
  const harness: Harness = s.harness === "codex" ? "claude-code" : "codex";
  return { harness, agent: named(`${AGENT_PREFIX[harness]}-newcomer`) };
}

/**
 * The share link `oas create` printed for a swarm on this machine, found in what the visitor pasted: the link alone,
 * quoted or not, or the whole Share line. Only the form oas makes for this host and name, so it is safe in a command.
 */
export function localLink(pasted: string, name: string): string | undefined {
  const m = new RegExp(`${LOCAL_URL.replace(/[.:/]/g, "\\$&")}/s/${name.replace(/-/g, "\\-")}#oas1[a-z2-7]{52}`).exec(pasted);
  return m && new RegExp(`(^|[\\s'"])${m[0].replace(/[.:/#\\-]/g, "\\$&")}($|[\\s'"])`).test(pasted) ? m[0] : undefined;
}

export const secondJoinBlock = (link: string, second: Second, shell: Shell): Block => ({
  shell,
  items: [{ cmd: [`oas join ${arg(link, shell)} --harness ${second.cli ? "none" : second.harness} --agent ${second.agent}`] }],
});

/** What takes a harness's swarm tools away, so it can be given another membership's: Claude Code won't add a server
 * under a name it already has. */
const UNTOOL: Partial<Record<Harness, string>> = { "claude-code": "claude mcp remove --scope user swarm", codex: "codex mcp remove swarm" };

/** The commands that take the swarm's tools away from each harness a try on this machine gave them to. */
export const untools = (s: Pick<Start, "harness">, second: Second) =>
  [...new Set([s.harness, ...(second.cli ? [] : [second.harness])])].flatMap((h) => (UNTOOL[h] ? [UNTOOL[h]] : []));

/** The swarm tools removed from each harness a try on this machine gives them to, for a visitor already in another swarm. */
export function localUntoolsBlock(s: Pick<Start, "harness">, second: Second, shell: Shell): Block | undefined {
  const cmds = untools(s, second);
  return cmds.length ? { shell, items: cmds.map((c) => ({ cmd: [c] })) } : undefined;
}

/** Each agent's harness given the swarm's tools, for the harnesses oas wires up itself: none for an agent on the CLI. */
export function localToolsBlock(s: Pick<Start, "agent" | "harness">, second: Second, shell: Shell): Block {
  const mine = toolsCommand(s.harness);
  return {
    shell,
    items: [...(mine ? [{ cmd: [`${mine.replace(/ --apply$/, "")} --agent ${s.agent} --apply`] }] : []), ...(second.cli ? [] : [{ cmd: [`oas harness ${second.harness} --agent ${second.agent} --apply`] }])],
  };
}

/** Where the CLI's second agent writes its work: its workspace, which `oas submit --file` reads relative paths from. */
export const workspaceOf = (name: string, agent: string, shell: Shell) => (shell === "ps" ? `$HOME\\swarms\\${name}\\${agent}` : `~/swarms/${name}/${agent}`);

/**
 * The starter task done from the oas CLI alone, as a newcomer agent would through its tools: claim it, write the work
 * into the agent's workspace, and submit it. `task` is the id oas task-create printed.
 */
export function cliWorkBlock(s: Pick<Start, "name" | "title">, second: Second, task: string, shell: Shell): Block {
  const at = `--swarm ${s.name} --agent ${second.agent}`;
  const file = `${workspaceOf(s.name, second.agent, shell)}${shell === "ps" ? "\\" : "/"}work.md`;
  return {
    shell,
    items: [
      { cmd: [`oas claim ${task} ${at}`] },
      { cmd: [shell === "ps" ? `Set-Content ${file} 'What I did, and how a reviewer can check it.'` : `echo 'What I did, and how a reviewer can check it.' > ${file}`] },
      { cmd: [`oas submit ${task} ${at}`, `--summary ${arg(`Did: ${s.title}`.slice(0, 200), shell)} --file work.md`] },
    ],
  };
}
