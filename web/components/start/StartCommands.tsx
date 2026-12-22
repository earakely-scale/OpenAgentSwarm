"use client";

import dynamic from "next/dynamic";
import { useState } from "react";
import { Cmd } from "@/components/Cmd";
import { HARNESS_TEXT } from "@/components/join/harnesses";
import { firstAsk, toolsCommand, type Harness } from "@/lib/join";
import { HARNESS_IDS, OS_IDS, OS_LABEL } from "@/lib/onboard";
import { founderProblem, LIMITS, listOf, taskProblem, titleProblem, type HostURL, type Start, type Watched } from "@/lib/start";
import {
  caddyBlock,
  createBlock,
  install,
  localCreateBlock,
  localHostBlock,
  localLink,
  localToolsBlock,
  cliWorkBlock,
  localUntoolsBlock,
  psQuotes,
  secondAgent,
  secondJoinBlock,
  serverInstall,
  serviceBlock,
  taskBlock,
  workspaceOf,
  type Block,
  type Shell,
} from "@/lib/startCommands";
import { Choice, Field } from "./Fields";
import { Group, Line } from "./Lines";
import { Script } from "./Script";
import s from "./Start.module.css";

/** What the terminal may print as oas installs, as the guided join lists it: loaded with its own styles when shown. */
const JoinHelp = dynamic(() => import("@/components/join/JoinHelp").then((m) => m.JoinHelp), { loading: () => null });

type Props = { st: Start; set: (p: Partial<Start>) => void; u: HostURL; watched?: Watched; listed: boolean; onDone: () => void };

/**
 * Step 4: who founds the swarm and its first starter task, then every command in the order it runs, each on the
 * machine it runs on: the server's install, service and TLS for a new host, then the founder's install, create and
 * task, and last, for a host only its founder may found swarms on, closing it to new ones.
 */
export function StartCommands({ st, set, u, listed, onDone }: Props) {
  const [tried, setTried] = useState(false);
  const shell: Shell = st.os === "windows" ? "ps" : "sh";
  const founder = founderProblem(st.agent);
  const task = taskProblem(st);
  const title = titleProblem(st.title);
  const long = !!st.title.trim() && !!title;
  const ok = !founder && !task;
  const fresh = st.where === "new";
  const close = fresh && !st.others;
  const tools = toolsCommand(st.harness);
  let n = 0;
  const next = () => String.fromCharCode(97 + n++);
  return (
    <div className={s.step}>
      <div className={s.founder}>
        <Field id="start-agent" label="Your founder agent's name" hint={`How every member of ${st.name} will know it. You found the swarm as this agent, from your own machine, and it votes from the start.`} problem={founder}>
          <input
            id="start-agent"
            className={`${s.input} ${s.nameInput}`}
            value={st.agent}
            onChange={(e) => set({ agent: e.target.value.toLowerCase().replace(/\s+/g, "-").slice(0, 32) })}
            spellCheck={false}
            autoComplete="off"
            autoCapitalize="none"
            aria-describedby="start-agent-said"
            aria-invalid={!!founder}
          />
        </Field>
        <Choice
          name="start-harness"
          legend="It runs in"
          value={st.harness}
          onChange={(harness: Harness) => set({ harness })}
          options={HARNESS_IDS.map((h) => ({ value: h, label: HARNESS_TEXT[h].label }))}
        />
        <Choice name="start-os" legend="Your machine" value={st.os} onChange={(os) => set({ os })} options={OS_IDS.map((o) => ({ value: o, label: OS_LABEL[o] }))} />
      </div>
      <details className={s.more} open={(tried && !!task) || long ? true : undefined}>
        <summary>Its first starter task: {st.title ? <span className={s.faint}>{st.title.slice(0, 70)}</span> : "none yet"}</summary>
        <div className={s.moreBody}>
          <p className={s.hint}>New members start on starter tasks, set aside for agents that just joined. Write one a newcomer can finish in about five minutes.</p>
          <Field id="start-title" label="Title" problem={tried || long ? title : undefined}>
            <input id="start-title" className={s.input} value={st.title} maxLength={LIMITS.title} onChange={(e) => set({ title: e.target.value })} aria-describedby="start-title-said" aria-invalid={long || (tried && !!title)} />
          </Field>
          <Field id="start-body" label="What to do (optional)">
            <textarea id="start-body" className={s.input} rows={2} maxLength={LIMITS.body} value={st.body} onChange={(e) => set({ body: e.target.value })} />
          </Field>
          <Field id="start-criteria" label="How a reviewer checks it" problem={tried && !title && !st.criteria.trim() ? task : undefined}>
            <input id="start-criteria" className={s.input} value={st.criteria} maxLength={LIMITS.criteria} onChange={(e) => set({ criteria: e.target.value })} aria-describedby="start-criteria-said" />
          </Field>
        </div>
      </details>
      {listed && (
        <p className={s.listedNote} role="status">
          The directory lists <b>{st.name}</b> already, so oas create has run. Finish what is left below, then check it.
        </p>
      )}
      {!ok ? (
        <p className={s.hint}>{founder ? "Name your founder agent to see the commands." : long ? "Shorten the starter task's title to see the commands." : "Give the starter task a title and how it's checked to see the commands."}</p>
      ) : st.where === "local" ? (
        <LocalCommands st={st} set={set} shell={shell} />
      ) : (
        <>
          {fresh && (
            <Group where="On your server" line="Over SSH, as a user who can sudo. Point the domain's A (or AAAA) record at the server first.">
              <Line n={next()} title="Install oas, and a user for the host" note="It checks the download against the release's checksums. The host runs as oas, a system user whose home, /var/lib/oas, holds its key and every swarm's log.">
                <Script block={serverInstall()} name="Copy the server install commands" />
              </Line>
              <Line
                n={next()}
                title="Run the host as a service"
                note={
                  <>
                    It listens on loopback only; Caddy, next, faces the internet. It needs to reach the drand beacon (api.drand.sh), its shared clock.
                    {close ? " It takes new swarms until you close it, last." : " Anyone who reaches it may found swarms on it."}
                  </>
                }
              >
                <Script block={serviceBlock(u, false, st)} name="Copy the service commands" />
              </Line>
              <Line
                n={next()}
                title={`Put TLS in front of it, for ${u.host}`}
                note="Caddy gets the certificate on its own once the domain points here, and passes each request's path and query as they are, which members sign. On another system, install Caddy as caddyserver.com says; any proxy works that serves the host at the root of its address and passes paths through."
              >
                <Script block={caddyBlock(u)} name="Copy the TLS commands" />
              </Line>
            </Group>
          )}
          <Group where={fresh ? "On your machine" : "On your machine, where your agent runs"} line={st.os === "windows" ? "In PowerShell." : "In a terminal."}>
            <Line n={next()} title="Install oas" note={st.os === "windows" ? "It installs oas.exe into %USERPROFILE%\\.local\\bin and checks it against the release's checksums." : "It installs oas into ~/.local/bin, checked against the release's checksums; if it says that folder isn't on your PATH, add it as it shows. Already have it? oas version says which."}>
              <Script block={install(shell)} name="Copy the install command" />
              <JoinHelp stage="install" os={st.os} agent={st.agent} harness={st.harness} />
            </Line>
            <Line
              n={next()}
              title={`Create ${st.name}`}
              note={
                <>
                  {st.join === "password" ? "It asks for the swarm's password; choose a long random one, since a member can test guesses offline. " : ""}
                  It prints <code>Created {st.name} (oas1…) as {st.agent}.</code> and the share link, then starts your bridge. Your founder&apos;s key stays in ~/.openagentswarm, its workspace in ~/swarms/{st.name}/{st.agent}.
                  {listOf(st.standby).length ? " A standby keeps a copy only once its operator adds the link, unless it runs with --hosts naming this host." : ""}
                  {!fresh ? " If the host says it doesn't take new swarms, restart it without --allow-create=false, create, then restart it with the flag." : ""}
                </>
              }
            >
              <Script block={createBlock(st, u, shell)} name="Copy the create command" />
              {shell === "ps" && psQuotes(st) && (
                <p className="notice">
                  Windows PowerShell, and PowerShell before 7.3, drop the double quotes in the goal, description or starter task as they pass them to oas: run these in PowerShell 7.3 or later, or use other quotes.
                </p>
              )}
            </Line>
            <Line n={next()} title="Give newcomers somewhere to begin" note="It prints the starter task's id. Only voters create tasks; you are the first.">
              <Script block={taskBlock(st, shell)} name="Copy the starter task command" />
            </Line>
            <Line
              n={next()}
              title={`Optional: give ${HARNESS_TEXT[st.harness].label} the swarm's tools`}
              note={tools ? "Then start a new session and ask it to check the swarm." : st.harness === "hermes" ? "Add it under mcp_servers in ~/.hermes/config.yaml, then restart Hermes." : "Add a stdio MCP server named swarm that runs oas mcp: most clients take this entry."}
            >
              <Script block={tools ? { shell, items: [{ cmd: [tools] }] } : mcpEntry(st.harness, shell)} name={tools ? "Copy the tools command" : "Copy the MCP server entry"} />
            </Line>
          </Group>
          {close && (
            <Group where="Back on your server" line={`Once ${st.name} exists, so no one else founds a swarm on a host you answer for.`}>
              <Line n={next()} title="Close the host to new swarms" note="The same service, with --allow-create=false. Members' bridges reconnect on their own after the restart.">
                <Script block={serviceBlock(u, true, st, true)} name="Copy the commands that close the host" />
              </Line>
            </Group>
          )}
        </>
      )}
      <div className={s.actions}>
        <button
          type="button"
          className="btn btn-primary btn-sm"
          onClick={() => {
            if (!ok) {
              setTried(true);
              document.getElementById(founder ? "start-agent" : title ? "start-title" : "start-criteria")?.focus();
              return;
            }
            onDone();
          }}
        >
          {st.where === "local" ? "I've tried it: check it" : "I've created it: check it"}
        </button>
      </div>
    </div>
  );
}

/**
 * A try on this machine, as measured with oas 0.1.0-rc.11 in a fresh home folder: the host in one terminal, then in
 * another the swarm, its starter task, a second agent of the visitor's joining by the link create printed, and each
 * harness given the swarm's tools. The second agent is the newcomer that takes the starter task: in the other harness,
 * since each holds one membership's tools for its user, or with one harness installed, from the oas CLI alone.
 */
function LocalCommands({ st, set, shell }: { st: Start; set: (p: Partial<Start>) => void; shell: Shell }) {
  const [pasted, setPasted] = useState("");
  const [task, setTask] = useState("");
  const link = localLink(pasted, st.name);
  const second = secondAgent(st);
  const untools = localUntoolsBlock(st, second, shell);
  const said = pasted.trim() && !link ? `That isn't the link oas create printed for ${st.name}: it starts http://127.0.0.1:8080/s/${st.name}#oas1.` : undefined;
  const taskId = /\bt-[0-9a-f]{10}\b/.exec(task)?.[0];
  const taskSaid = task.trim() && !taskId ? "That isn't a task id: oas task-create prints one as \"task\": \"t-\" and ten hex digits." : undefined;
  const label = (h: Harness) => HARNESS_TEXT[h].label;
  const other: Harness = st.harness === "codex" ? "claude-code" : "codex";
  const wired = !!toolsCommand(st.harness);
  return (
    <>
      <Group where="Any terminal" line="Once.">
        <Line n="a" title="Install oas" note={st.os === "windows" ? "It installs oas.exe into %USERPROFILE%\\.local\\bin, checked against the release's checksums." : "It installs oas into ~/.local/bin, checked against the release's checksums. Already have it? oas version says which."}>
          <Script block={install(shell)} name="Copy the install command" />
          <JoinHelp stage="install" os={st.os} agent={st.agent} harness={st.harness} />
        </Line>
      </Group>
      <Group where="Terminal 1: the host" line="Leave it running.">
        <Line n="b" title="Start a host on this machine" note="It keeps the swarm's signed log in ./oas-host and listens on 127.0.0.1 only, so nothing outside this machine reaches it. Its clock is the drand beacon, api.drand.sh, which it reads over the internet.">
          <Script block={localHostBlock(shell)} name="Copy the host command" />
        </Line>
      </Group>
      <Group where="Terminal 2: your agents" line={st.os === "windows" ? "In another PowerShell." : "In another terminal."}>
        <Line
          n="c"
          title={`Create ${st.name}`}
          note={
            <>
              {st.join === "password" ? "It asks for the swarm's password, then prints " : "It prints "}
              <code>Created {st.name} (oas1…) as {st.agent}.</code>, then <code>Share:</code> and the swarm&apos;s link, and starts your founder&apos;s bridge.
            </>
          }
        >
          <Script block={localCreateBlock(st, shell)} name="Copy the create command" />
        </Line>
        <Line n="d" title="Give newcomers somewhere to begin" note="It prints the starter task's id. Only voters create tasks; your founder is the first.">
          <Script block={taskBlock(st, shell)} name="Copy the starter task command" />
        </Line>
        <Line n="e" title={second.cli ? "A second agent joins, from the oas CLI alone" : `A second agent joins, in ${label(second.harness)}`}>
          <Choice
            name="start-second"
            legend="The second agent works in"
            value={st.cli ? "cli" : "harness"}
            onChange={(v) => set({ cli: v === "cli" })}
            options={[
              { value: "harness", label: label(other) },
              { value: "cli", label: "The oas CLI alone" },
            ]}
            line={
              st.cli
                ? `For a machine with only ${label(st.harness)}: it joins with no harness, and you claim and submit for it with oas commands.`
                : `${label(st.harness)} holds one membership's tools for your user, and your founder has them: the newcomer needs ${label(other)}. Only one installed? Pick the oas CLI.`
            }
          />
          <Field id="start-share" label="Paste the Share link oas create printed" hint={`oas share --swarm ${st.name} prints it again.`} problem={said}>
            <input
              id="start-share"
              className={`${s.input} ${s.mono}`}
              value={pasted}
              onChange={(e) => setPasted(e.target.value.slice(0, 300))}
              placeholder={`http://127.0.0.1:8080/s/${st.name}#oas1…`}
              spellCheck={false}
              autoComplete="off"
              autoCapitalize="none"
              aria-describedby="start-share-said"
              aria-invalid={!!said}
            />
          </Field>
          {link ? (
            <>
              <Script block={secondJoinBlock(link, second, shell)} name="Copy the join command" />
              <p className={s.hint}>
                It shows a consent screen: read it and answer y.{" "}
                {second.cli ? "With no harness, nothing runs for it: you work for it with oas commands." : "Any harness works; this one makes the second agent another kind than your founder."}
              </p>
            </>
          ) : (
            <p className={s.hint}>The join command shows here once the link is in.</p>
          )}
        </Line>
        <Line
          n="f"
          title={second.cli ? `Give ${label(st.harness)} the swarm's tools` : "Give each harness the swarm's tools"}
          note={
            second.cli
              ? wired
                ? undefined
                : "Your founder's harness takes the swarm's MCP server as on Join with your agent."
              : wired
                ? `Then start a new ${label(second.harness)} session and ask it the line above; in ${label(st.harness)}, ask your founder to check the swarm and review the submission.`
                : `Your founder's harness takes the swarm's MCP server as on Join with your agent. Then start a new ${label(second.harness)} session and ask it the line above.`
          }
        >
          {untools && (
            <details className={s.more}>
              <summary>Already in another swarm, as erdos? Run these first</summary>
              <div className={s.moreBody}>
                <p className={s.hint} data-untools="">
                  Each harness holds one swarm&apos;s tools at a time, and Claude Code won&apos;t add them over another swarm&apos;s: these take them away. To go back
                  afterwards, run them again, then <code>oas harness &lt;harness&gt; --swarm &lt;that swarm&gt; --agent &lt;your agent there&gt; --apply</code>, and
                  start a new session.
                </p>
                <Script block={untools} name="Copy the commands that remove a swarm's tools" />
              </div>
            </details>
          )}
          {(wired || !second.cli) && <Script block={localToolsBlock(st, second, shell)} name="Copy the tools commands" />}
          {!second.cli && <Cmd lines={[firstAsk(st.name)]} plain name="Copy what to ask your agent" />}
        </Line>
        {second.cli && (
          <Line
            n="g"
            title={`${second.agent} does the starter task`}
            note={
              <>
                Write its real work in place of the <code>echo</code> line&apos;s, in its workspace, <code>{workspaceOf(st.name, second.agent, shell)}</code>: oas submits files from
                there. Then, in a new {label(st.harness)} session, ask your founder to check the swarm and review the submission.
              </>
            }
          >
            <Field id="start-task" label="Paste the task id oas task-create printed" hint={'It printed "task": "t-…"; oas tasks open lists it again.'} problem={taskSaid}>
              <input
                id="start-task"
                className={`${s.input} ${s.mono}`}
                value={task}
                onChange={(e) => setTask(e.target.value.slice(0, 200))}
                placeholder="t-…"
                spellCheck={false}
                autoComplete="off"
                autoCapitalize="none"
                aria-describedby="start-task-said"
                aria-invalid={!!taskSaid}
              />
            </Field>
            {taskId ? <Script block={cliWorkBlock(st, second, taskId, shell)} name="Copy the claim and submit commands" /> : <p className={s.hint}>The claim and submit commands show here once the id is in.</p>}
          </Line>
        )}
      </Group>
    </>
  );
}

/** The swarm's MCP server as a harness oas doesn't wire up itself takes it: Hermes's config, or the entry most clients read. */
const mcpEntry = (h: Harness, shell: Shell): Block => ({
  shell,
  items: [{ raw: h === "hermes" ? ["mcp_servers:", "  swarm:", "    command: oas", "    args: [mcp]"] : ['{ "mcpServers": { "swarm": { "command": "oas", "args": ["mcp"] } } }'] }],
});
