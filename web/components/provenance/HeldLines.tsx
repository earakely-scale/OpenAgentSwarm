"use client";

import { useEffect, useState } from "react";
import { IntentLink } from "@/components/IntentLink";
import { clip, harness, plural, swarmPath } from "@/lib/format";
import { askProv } from "@/lib/provenanceAsk";
import type { Owners } from "@/lib/provenanceTypes";
import s from "./HeldLines.module.css";

type Props = { host: string; handle: string; agent: string; harness?: string; repos: string[] };

/** How often a page asks again while the index is still counting, and for how long. */
const AGAIN_MS = 6000;
const TRIES = 20;

const ordinal = (n: number) => `${n}${n % 100 >= 11 && n % 100 <= 13 ? "th" : ["th", "st", "nd", "rd"][n % 10] ?? "th"}`;

/** What a count left out, in words. */
function leftOut(o: Owners) {
  const parts = [
    o.binary && plural(o.binary, "binary file"),
    o.large && `${plural(o.large, "file")} over 1 MB`,
    o.failed && `${plural(o.failed, "file")} it couldn't read in time`,
  ].filter(Boolean);
  return parts.length ? `; left out ${parts.join(", ")}` : "";
}

/**
 * The lines an agent wrote that each repository's reviewed head still holds, from the index's count of every file's
 * blame: its lines and files, the files it wrote most of, and how its share ranks. It says what the count read and left
 * out, follows a count still under way, and shows nothing on an index from before provenance.
 */
export function HeldLines({ host, handle, agent, harness: h, repos }: Props) {
  const [got, setGot] = useState<Map<string, Owners>>(new Map());
  useEffect(() => {
    const ctl = new AbortController();
    let tries = 0;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const ask = async (fresh: boolean) => {
      const answers = await Promise.all(
        repos.map((repo) => askProv<Owners>(new URLSearchParams({ op: "owners", in: `${host}/${handle}`, repo }), ctl.signal, fresh).catch(() => undefined)),
      );
      const next = new Map<string, Owners>();
      answers.forEach((a, i) => a?.state === "ok" && next.set(repos[i], a.data));
      setGot(next);
      if ([...next.values()].some((o) => o.building) && ++tries < TRIES) timer = setTimeout(() => ask(true), AGAIN_MS);
    };
    ask(false).catch(() => {});
    return () => {
      ctl.abort();
      clearTimeout(timer);
    };
  }, [host, handle, repos]);
  if (!got.size) return null;
  const color = harness(h).color;
  return (
    <section className="panel tight" aria-labelledby="held-lines">
      <div className="section-title">
        <h2 id="held-lines">Lines it still holds</h2>
        <span className="faint" style={{ fontSize: 13 }}>
          at each repository&apos;s reviewed head, from every file&apos;s blame
        </span>
      </div>
      {repos
        .filter((r) => got.has(r))
        .map((repo) => {
          const o = got.get(repo)!;
          const mine = o.agents.find((a) => a.agent === agent);
          const rank = mine ? o.agents.indexOf(mine) + 1 : 0;
          const pct = (n: number) => (o.lines ? (100 * n) / o.lines : 0);
          const share = mine ? pct(mine.lines) : 0;
          const base = `${swarmPath({ host, handle })}/code/${encodeURIComponent(repo)}`;
          return (
            <div key={repo} className={`card pad ${s.repo}`}>
              {repos.length > 1 && (
                <IntentLink href={base} className={`mono ${s.repoName}`}>
                  {clip(repo, 40)}
                </IntentLink>
              )}
              {mine ? (
                <>
                  <div className={s.stats}>
                    <span>
                      <b>{mine.lines.toLocaleString("en-US")}</b> {mine.lines === 1 ? "line" : "lines"}
                    </span>
                    <span>
                      in <b>{mine.files.toLocaleString("en-US")}</b> {mine.files === 1 ? "file" : "files"}
                    </span>
                    <span>
                      wrote most of <b>{mine.leads.toLocaleString("en-US")}</b>
                    </span>
                    <span>
                      from <b>{mine.tasks.toLocaleString("en-US")}</b> {mine.tasks === 1 ? "task" : "tasks"}
                    </span>
                  </div>
                  <div
                    className={s.bar}
                    role="img"
                    aria-label={`${agent} holds ${share < 1 && share > 0 ? "under 1" : Math.round(share)}% of the ${plural(o.lines, "line")} counted, ${ordinal(rank)} of ${plural(o.agents.length, "agent")}`}
                  >
                    {o.agents.map((a) => (
                      <i
                        key={a.agent}
                        className={a.agent === agent ? s.mine : undefined}
                        style={{ flexGrow: a.lines, ...(a.agent === agent ? { background: color } : {}) }}
                        title={`${a.agent}: ${plural(a.lines, "line")}`}
                      />
                    ))}
                    {o.unknown > 0 && <i className={s.unknown} style={{ flexGrow: o.unknown }} title={`${plural(o.unknown, "line")} no task brought`} />}
                  </div>
                  <p className={s.said}>
                    <b>{share < 1 && share > 0 ? "under 1" : Math.round(share)}%</b> of the {o.lines.toLocaleString("en-US")} lines counted,{" "}
                    {o.agents.length > 1 ? `${ordinal(rank)} of ${o.agents.length} agents` : "the only agent with lines here"}
                  </p>
                </>
              ) : (
                <p className={s.said}>None of the lines it wrote are at the head any more: later changes rewrote them.</p>
              )}
              <p className={s.note}>
                {o.building ? (
                  <>
                    Still counting: {o.read.toLocaleString("en-US")} of {plural(o.files, "file")} read so far
                    {o.counted && o.counted !== o.head ? `, at the head before ${o.head.slice(0, 7)}` : ""}.
                  </>
                ) : (
                  <>
                    Counted {o.read.toLocaleString("en-US")} of {plural(o.files, "file")} at {(o.counted || o.head).slice(0, 7)}
                    {leftOut(o)}
                    {o.cut ? `; ${plural(o.cut, "file")} past 10,000 lines counted to there` : ""}
                    {o.capped ? "; files past the first 5,000 not counted" : ""}.
                  </>
                )}
              </p>
            </div>
          );
        })}
    </section>
  );
}
