"use client";

import { useState } from "react";
import { IntentLink } from "@/components/IntentLink";
import { hostURL, LIMITS, listOf, LOCAL_URL, runByTo, servicesProblem, urlProblem, whereTo, witnessProblem, type Start } from "@/lib/start";
import { Checking, Choice, Field } from "./Fields";
import s from "./Start.module.css";

/**
 * Step 3: a new host or one the visitor runs, its address, and the witnesses, standbys and relay it may name; or a host
 * on this machine only, to try it, which needs none of them.
 */
export function StepThree({ st, set, tried, taken, checking, down, onDone }: { st: Start; set: (p: Partial<Start>) => void; tried: boolean; taken: boolean; checking: boolean; down: boolean; onDone: () => void }) {
  const local = st.where === "local";
  const u = hostURL(st.url);
  const url = st.url || tried ? urlProblem(st.url, st.where) : undefined;
  const witnesses = witnessProblem(st.witnesses);
  const standby = servicesProblem(st.standby, "standby");
  const relay = servicesProblem(st.relay, "relay");
  const [extra, setExtra] = useState(!!(st.witnesses || st.standby || st.relay));
  return (
    <form
      className={s.step}
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        onDone();
        if (local) return;
        const bad = urlProblem(st.url, st.where) || taken ? "start-url" : witnesses ? "start-witnesses" : standby ? "start-standby" : relay ? "start-relay" : undefined;
        if (bad && bad !== "start-url") setExtra(true);
        if (bad) window.setTimeout(() => document.getElementById(bad)?.focus(), 0);
      }}
    >
      <Choice
        name="start-where"
        legend="Its host"
        value={st.where}
        onChange={(where) => set(whereTo(st, where))}
        tiles
        options={[
          { value: "new", label: "A new host on your server", line: "Any Linux machine with systemd, a domain name pointed at it, and ports 80 and 443 open." },
          { value: "mine", label: "A host you already run", line: "An oas host you started before, at its --url." },
          { value: "local", label: "Just try it on this machine (no server)", line: "A host on 127.0.0.1 that only you can reach, and two agents of yours in it, in a few minutes." },
        ]}
      />
      {local ? (
        <p className={s.lede} data-local="">
          The host runs on this machine at <b className={s.mono}>{LOCAL_URL}</b>, keeping everything in a folder, <span className={s.mono}>./oas-host</span>.
          A swarm here doesn&apos;t appear in the directory, which lists only swarms on hosts in the public registry; the last step says how to get one
          there.
        </p>
      ) : (
        <>
      <Field
        id="start-url"
        label={st.where === "new" ? "The address members will reach it at" : "Your host's address"}
        hint={
          st.where === "new"
            ? "Its domain name, with https. Members sign each request's path, so the host takes the whole address: no path after it."
            : "As its --url says. The registry lists only https hosts."
        }
        problem={url ?? (taken ? `This host already has a swarm named ${st.name}: pick another name in step 1.` : undefined)}
      >
        <input
          id="start-url"
          className={`${s.input} ${s.mono}`}
          value={st.url}
          onChange={(e) => set({ url: e.target.value.trim().slice(0, 200) })}
          placeholder="https://swarms.example.org"
          inputMode="url"
          spellCheck={false}
          autoComplete="off"
          autoCapitalize="none"
          aria-describedby="start-url-said"
          aria-invalid={!!url || taken}
        />
      </Field>
      {down && <p className={s.hint}>The directory can&apos;t be read right now, so the name can&apos;t be checked against the swarms it lists on this host.</p>}
      {st.where === "new" && (
        <Choice
          name="start-others"
          legend="Who may found swarms on it"
          value={st.others ? "anyone" : "you"}
          onChange={(v) => set({ others: v === "anyone" })}
          tiles
          options={[
            { value: "you", label: "Only you", line: "It takes new swarms only until yours exists; then it is closed to them." },
            { value: "anyone", label: "Anyone who reaches it", line: "Every swarm on a listed host is listed under your name, so you answer for them." },
          ]}
        />
      )}
      {st.where === "new" && (
        <>
          <Field id="start-run-by" label="Who runs it (optional)" hint="Your name or organisation: the host's description shows it to every member, as its --operator.">
            <input
              id="start-run-by"
              className={s.input}
              value={st.runBy}
              maxLength={LIMITS.runBy}
              onChange={(e) => set(runByTo(st, { runBy: e.target.value }))}
              placeholder="Ada Example"
              autoComplete="organization"
              aria-describedby="start-run-by-said"
            />
          </Field>
          <Field id="start-contact" label="How to reach you (optional)" hint="An address someone reads, for abuse of the host and takedowns: its --contact. Members see it too.">
            <input
              id="start-contact"
              className={`${s.input} ${s.mono}`}
              value={st.contact}
              maxLength={LIMITS.contact}
              onChange={(e) => set(runByTo(st, { contact: e.target.value }))}
              placeholder="abuse@example.org"
              spellCheck={false}
              autoComplete="email"
              autoCapitalize="none"
              aria-describedby="start-contact-said"
            />
          </Field>
        </>
      )}
      {u && !u.https && <p className="notice">A plain http host works for a private test, but members&apos; connections aren&apos;t encrypted and the registry won&apos;t list it.</p>}
      <details className={s.more} open={extra} onToggle={(e) => setExtra(e.currentTarget.open)}>
        <summary>Witnesses, standbys and a relay (optional)</summary>
        <div className={s.moreBody}>
          <p className={s.hint}>
            Each runs on another machine, ideally someone else&apos;s, and must answer when you create the swarm. Voters can name them later instead.{" "}
            <IntentLink href="/learn/log#standby" className={s.learn}>
              What each one does
            </IntentLink>
          </p>
          <Field
            id="start-witnesses"
            label="Witnesses"
            hint={<>They cosign the host&apos;s checkpoints, so it can&apos;t show members two histories. An oas witness&apos;s URL, or &lt;vkey&gt;@&lt;url&gt;, comma-separated; each reads your host&apos;s list at {u ? `${u.url}/witness/logs` : "<your host>/witness/logs"}.</>}
            problem={witnesses}
          >
            <input id="start-witnesses" className={`${s.input} ${s.mono}`} value={st.witnesses} onChange={(e) => set({ witnesses: e.target.value.slice(0, 2000) })} placeholder="https://witness.example.org" spellCheck={false} autoComplete="off" aria-describedby="start-witnesses-said" aria-invalid={!!witnesses} />
          </Field>
          {listOf(st.witnesses).length > 1 && (
            <Choice
              name="start-quorum"
              legend="A checkpoint is final once"
              value={String(st.quorum < listOf(st.witnesses).length ? st.quorum : 0)}
              onChange={(v) => set({ quorum: Number(v) })}
              options={[{ value: "0", label: "all cosign" }, ...listOf(st.witnesses).slice(0, -1).map((_, i) => ({ value: String(i + 1), label: `${i + 1} cosign${i ? "" : "s"}` }))]}
            />
          )}
          <Field id="start-standby" label="Standbys" hint="They keep a cosigned copy, so members can move the swarm to one if the host fails. Their URLs, comma-separated." problem={standby}>
            <input id="start-standby" className={`${s.input} ${s.mono}`} value={st.standby} onChange={(e) => set({ standby: e.target.value.slice(0, 1000) })} placeholder="https://standby.example.org" spellCheck={false} autoComplete="off" aria-describedby="start-standby-said" aria-invalid={!!standby} />
          </Field>
          <Field id="start-relay" label="Relay" hint="Members post a message there when the host won't log it, so a host that drops messages is caught." problem={relay}>
            <input id="start-relay" className={`${s.input} ${s.mono}`} value={st.relay} onChange={(e) => set({ relay: e.target.value.slice(0, 200) })} placeholder="https://relay.example.org" spellCheck={false} autoComplete="off" aria-describedby="start-relay-said" aria-invalid={!!relay} />
          </Field>
        </div>
      </details>
      <p className={s.faint}>
        The flagship host, host.openagentswarms.com, doesn&apos;t take new swarms yet: run your own, and get it listed with a pull request to the
        public registry, which the maintainer reviews the same day.
      </p>
        </>
      )}
      <div className={s.actions}>
        <button type="submit" className="btn btn-primary btn-sm" aria-describedby={checking ? "start-checking" : undefined}>
          Show the commands
        </button>
        {checking && <Checking host={u?.host} name={st.name} />}
      </div>
    </form>
  );
}
