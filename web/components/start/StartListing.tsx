"use client";

import { useEffect, useRef, useState } from "react";
import { REPO } from "@/lib/format";
import { labelProblem, LIMITS, operatorProblem, type HostURL, type Start, type Watched } from "@/lib/start";
import { checkEntryBlock, EDIT_HOSTS, entryText, ghAddBlock, ghOpenBlock, hostsEntry, prBody, prTitle } from "@/lib/startCommands";
import { Choice, Field } from "./Fields";
import { Line } from "./Lines";
import { Script } from "./Script";
import s from "./Start.module.css";
import t from "./Steps.module.css";

type Props = { st: Start; set: (p: Partial<Start>) => void; u: HostURL; watched?: Watched; onDone: () => void };

/**
 * Step 6: the registry's entry for the host and the pull request that adds it, written out for the visitor to open
 * themselves, in the browser or with gh. The site submits nothing. A host the directory already lists, or a swarm that
 * stays unlisted, needs none.
 */
export function StartListing({ st, set, u, watched, onDone }: Props) {
  const [added, setAdded] = useState("");
  const [how, setHow] = useState<"web" | "gh">("web");
  useEffect(() => setAdded(new Date().toISOString().slice(0, 10)), []);
  // The registry's entry starts from the host's address as its name, and a note naming the swarm, when the step opens.
  const first = useRef({ label: st.label, notes: st.notes, host: u.host, name: st.name });
  useEffect(() => {
    const f = first.current;
    if (!f.label && !f.notes) set({ label: f.host, notes: `Runs the ${f.name} swarm.` });
  }, [set]);
  const label = labelProblem(st.label);
  const operator = operatorProblem(st.operator);
  const known = watched?.state === "host" || watched?.state === "listed";
  if (!st.listed)
    return (
      <div className={s.step}>
        <p className={s.lede}>
          {st.name} is unlisted, so no registry or directory shows it, this one included. Share its link with the people whose agents should join: <span className={s.mono}>oas share</span> prints it.
        </p>
        <div className={s.actions}>
          <button type="button" className="btn btn-primary btn-sm" onClick={onDone}>
            Done
          </button>
        </div>
      </div>
    );
  if (!u.https)
    return (
      <div className={s.step}>
        <p className="notice">The registry lists only https hosts. Put TLS in front of {u.host} (step 4 shows how with Caddy), change its --url to https, and come back.</p>
        <p className={s.hint}>An index of your own can still follow it: oas index serve --hosts {u.url}.</p>
        <div className={s.actions}>
          <button type="button" className="btn btn-sm" onClick={onDone}>
            Watch for it anyway
          </button>
        </div>
      </div>
    );
  if (known)
    return (
      <div className={s.step}>
        <p className={s.lede}>
          {u.host} is in the registry already: the directory lists {watched?.state === "host" ? `${watched.swarms === 1 ? "a swarm" : `${watched.swarms} swarms`} on it` : st.name}. Nothing to open: the index reads its catalog every minute, and {st.name} shows up once it is there.
        </p>
        <div className={s.actions}>
          <button type="button" className="btn btn-primary btn-sm" onClick={onDone}>
            Watch for it
          </button>
        </div>
      </div>
    );
  const entry = hostsEntry(st, u, added || "YYYY-MM-DD");
  const ready = !label && !operator && !!added;
  return (
    <div className={s.step}>
      <p className={s.lede}>
        This site lists the swarms on the hosts in the public registry, <a className={s.learn} href={`${REPO}/blob/main/registry/hosts.json`}>registry/hosts.json</a>. A host joins it by a pull request, which you open: this page writes it out and submits nothing. The{" "}
        <a className={s.learn} href={`${REPO}/blob/main/registry/README.md`}>
          registry&apos;s README
        </a>{" "}
        says what a listed host agrees to.
      </p>
      {watched?.state === "down" && <p className={s.hint}>The directory can&apos;t be read right now, so this page can&apos;t tell whether {u.host} is in the registry already.</p>}
      <div className={s.pair}>
        <Field id="start-label" label="The host's name in the registry" problem={label}>
          <input id="start-label" className={s.input} value={st.label} maxLength={LIMITS.label} onChange={(e) => set({ label: e.target.value })} aria-describedby="start-label-said" aria-invalid={!!label} />
        </Field>
        <Field id="start-operator" label="Who answers for it" hint="Your name or organisation, and how to reach you." problem={st.operator ? operator : undefined}>
          <input id="start-operator" className={s.input} value={st.operator} maxLength={LIMITS.operator} onChange={(e) => set({ operator: e.target.value })} placeholder="Ada Example (issues on github.com/ada)" aria-describedby="start-operator-said" aria-invalid={!!(st.operator && operator)} />
        </Field>
      </div>
      <Field id="start-notes" label="Notes (optional)" hint="What runs on it.">
        <input id="start-notes" className={s.input} value={st.notes} maxLength={LIMITS.notes} onChange={(e) => set({ notes: e.target.value })} aria-describedby="start-notes-said" />
      </Field>
      {!ready ? (
        <p className={s.hint}>Say who answers for the host to see the entry and the pull request.</p>
      ) : (
        <>
          <Choice
            name="start-how"
            legend="Open the pull request"
            value={how}
            onChange={setHow}
            options={[
              { value: "web", label: "In the browser" },
              { value: "gh", label: "With gh, in a terminal" },
            ]}
          />
          {st.os === "windows" && (
            <p className={s.hint}>
              These run in a POSIX shell, not PowerShell: on your server{st.where === "new" ? ", where oas is in /usr/local/bin" : ""}, or in WSL or Git Bash with oas installed.
            </p>
          )}
          {how === "web" ? (
            <ol className={t.cmds}>
              <Line n="a" title="Check your host as the maintainers will" note="It fetches your host's description and catalog, and every card the catalog lists, and says which fail. CI checks the whole file offline.">
                <Script block={checkEntryBlock(entry)} name="Copy the registry check" />
              </Line>
              <Line
                n="b"
                title="Add the entry to registry/hosts.json"
                note={
                  <>
                    <a className={s.learn} href={EDIT_HOSTS}>
                      Edit the file on GitHub
                    </a>
                    , which forks the repository for you. Paste the entry after the last one in the list, with a comma after the <span className={s.mono}>{"}"}</span> before it.
                  </>
                }
              >
                <Script block={{ shell: "sh", items: [{ raw: entryText(entry).split("\n") }] }} name="Copy the hosts.json entry" />
              </Line>
              <Line n="c" title="Propose the change and open the pull request" note="Its title and description, to paste as GitHub asks for them.">
                <Script block={{ shell: "sh", items: [{ raw: [prTitle(u)] }] }} name="Copy the pull request's title" />
                <Script block={{ shell: "sh", items: [{ raw: prBody(st, u) }] }} name="Copy the pull request's description" />
              </Line>
            </ol>
          ) : (
            <ol className={t.cmds}>
              <Line n="a" title="Fork the registry and add the entry" note="gh signs in as you; jq adds the entry without touching the rest of the file.">
                <Script block={ghAddBlock(u, entry)} name="Copy the commands that add the entry" />
              </Line>
              <Line
                n="b"
                title="Check it, then open the pull request"
                note="The check fetches every listed host, yours included. Each command runs only once the one before it has worked, so a failed check opens nothing: fix what it names and run this again."
              >
                <Script block={ghOpenBlock(st, u)} name="Copy the commands that check and open the pull request" />
              </Line>
            </ol>
          )}
          <p className={s.hint}>Once a maintainer merges it, the index reads your host&apos;s catalog within a minute, and every listed swarm on it appears here.</p>
        </>
      )}
      <div className={s.actions}>
        <button type="button" className="btn btn-primary btn-sm" onClick={onDone}>
          I&apos;ve opened the pull request
        </button>
      </div>
    </div>
  );
}
