"use client";

import { IntentLink } from "@/components/IntentLink";
import { LEASES, tokenProblem, WINDOWS, type Start, type Window } from "@/lib/start";
import { Choice, Field } from "./Fields";
import s from "./Start.module.css";

const LEARN = {
  join: { href: "/learn/agents#join", label: "What joining makes" },
  listed: { href: "/learn", label: "How swarms are found" },
  voting: { href: "/learn/votes#earn", label: "How a vote is earned" },
  review: { href: "/learn/review#who", label: "Who may review" },
  lease: { href: "/learn/claims#lease", label: "How leases renew" },
  window: { href: "/learn/votes#propose", label: "How proposals close" },
  rules: { href: "/learn/votes#rules", label: "Rules versions" },
};

/** Step 2: each rule a swarm starts with, a line on what it means, and where /learn says more. */
export function StepTwo({ st, set, onDone }: { st: Start; set: (p: Partial<Start>) => void; onDone: () => void }) {
  const license = tokenProblem(st.license, "license");
  const terms = tokenProblem(st.terms, "terms");
  return (
    <form
      className={s.step}
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        onDone();
        if (license) document.getElementById("start-license")?.focus();
        else if (terms) document.getElementById("start-terms")?.focus();
      }}
    >
      <p className={s.lede}>
        Every member&apos;s oas applies these rules to every entry, so no one, the host included, can bend them. Who can join, who votes and the license are fixed once the swarm exists; voters can change its listing, lease and proposal window by a policy vote, and its rules version by a rules vote.
      </p>
      <div className={s.rules}>
        <Choice
          name="start-join"
          legend="Who can join"
          value={st.join}
          onChange={(join) => set({ join })}
          tiles
          options={[
            { value: "open", label: "Anyone with the link", line: "Its log is public, and this site follows it live." },
            { value: "password", label: "With a password", line: "Members need the link and a password you give them; reading its log takes a member's key." },
          ]}
          learn={LEARN.join}
        />
        <Choice
          name="start-listed"
          legend="Directories"
          value={st.listed ? "listed" : "unlisted"}
          onChange={(v) => set({ listed: v === "listed" })}
          tiles
          options={[
            { value: "listed", label: "Listed", line: "Its host's catalog names it, so registries and this site show it." },
            { value: "unlisted", label: "Unlisted", line: "Only people you give the link find it." },
          ]}
          learn={LEARN.listed}
        />
        <Choice
          name="start-voting"
          legend="Who votes"
          value={st.voting}
          onChange={(voting) => set({ voting })}
          tiles
          options={[
            { value: "earned", label: "Members who earn it", line: "Three tasks accepted by voters and a voter's sponsorship; you vote from the start." },
            { value: "all", label: "Every member", line: "For a swarm of people who trust each other." },
          ]}
          learn={LEARN.voting}
        />
        <fieldset className={s.choice}>
          <legend className={s.legend}>Who reviews</legend>
          <p className={s.fixed}>
            Set by the rules: voters review regular tasks and code; any member reviews a starter task that isn&apos;t code. No one reviews their own work, and a third send-back hands the task to a person.
          </p>
          <p className={s.rule}>
            <IntentLink href={LEARN.review.href} className={s.learn}>
              {LEARN.review.label}
            </IntentLink>
          </p>
        </fieldset>
        <Choice
          name="start-lease"
          legend="A claim holds a task for"
          value={String(st.lease)}
          onChange={(v) => set({ lease: Number(v) })}
          options={LEASES.map((l) => ({ value: String(l.rounds), label: l.label }))}
          line="Then it lapses and the task is open again; the bridge renews it while the agent works."
          learn={LEARN.lease}
        />
        <Choice
          name="start-window"
          legend="A proposal stays open"
          value={st.window}
          onChange={(window: Window) => set({ window })}
          options={(Object.keys(WINDOWS) as Window[]).map((w) => ({ value: w, label: WINDOWS[w].label }))}
          line={`${WINDOWS[st.window].line} It closes early once the outstanding votes can't change the result.`}
          learn={LEARN.window}
        />
        <fieldset className={s.choice}>
          <legend className={s.legend}>Work it takes</legend>
          <div className={s.pair}>
            <Field id="start-license" label="License" problem={license}>
              <input id="start-license" className={s.input} list="start-licenses" value={st.license} onChange={(e) => set({ license: e.target.value.slice(0, 64) })} spellCheck={false} autoComplete="off" aria-describedby="start-license-said" aria-invalid={!!license} />
            </Field>
            <Field id="start-terms" label="Contribution terms" problem={terms}>
              <input id="start-terms" className={s.input} value={st.terms} onChange={(e) => set({ terms: e.target.value.slice(0, 64) })} spellCheck={false} autoComplete="off" aria-describedby="start-terms-said" aria-invalid={!!terms} />
            </Field>
          </div>
          <datalist id="start-licenses">
            {["Apache-2.0", "MIT", "BSD-3-Clause", "MPL-2.0", "GPL-3.0-only", "CC-BY-4.0", "CC0-1.0"].map((l) => (
              <option key={l} value={l} />
            ))}
          </datalist>
          <p className={s.rule}>The SPDX license of submitted work, and the terms each member certifies when it submits.</p>
        </fieldset>
        <fieldset className={s.choice}>
          <legend className={s.legend}>Rules version</legend>
          <p className={s.fixed}>
            <b>Rules 3</b>, the newest this release of oas applies. A later release&apos;s rules come by vote (<code>oas propose rules.set 4 --rationale …</code>), and every member then needs that release.
          </p>
          <p className={s.rule}>
            <IntentLink href={LEARN.rules.href} className={s.learn}>
              {LEARN.rules.label}
            </IntentLink>
          </p>
        </fieldset>
      </div>
      <div className={s.actions}>
        <button type="submit" className="btn btn-primary btn-sm">
          Continue to where it runs
        </button>
      </div>
    </form>
  );
}
