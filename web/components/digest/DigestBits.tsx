import { Fragment } from "react";
import { Avatar } from "@/components/Avatar";
import days from "@/components/days/Days.module.css";
import { IntentLink } from "@/components/IntentLink";
import { MarkSentence, markPath } from "@/components/milestones/MarkSentence";
import { Nothing } from "@/components/states/Nothing";
import { PartFailed } from "@/components/states/PartFailed";
import { proposalKind } from "@/components/ProposalBits";
import type { CodeDay } from "@/lib/dayRead";
import type { Counts } from "@/lib/dayNumbers";
import { dateLabel, hhmm, keyOf, type Accept, type AgentDay } from "@/lib/days";
import { DECL_KIND_LABEL } from "@/lib/declKinds";
import { byKind, type PatchDecl } from "@/lib/declsPatch";
import { prevName, spanWord, stamp, whyNotable, type Report } from "@/lib/digest";
import type { Debate, Highlight, ReportReads } from "@/lib/digestRead";
import { searchHref } from "@/lib/findPaths";
import { clip, plain, plural, swarmPath } from "@/lib/format";
import { isoOf, type Mark, type Tone } from "@/lib/marks";
import { ordinal } from "@/lib/milestones";
import { groupName, type Group, type Result } from "@/lib/results";
import { agentPath, codePath, taskPath } from "@/lib/swarm";
import type { Proposal } from "@/lib/types";

type Where = { id: string; host: string; handle: string };

const n = (x: number) => x.toLocaleString("en-US");

/** The span's numbers, as its masthead gives them. */
export function Numbers({ c }: { c: Counts }) {
  const rows: [string, number, boolean?][] = [
    ["accepted", c.accepted, true],
    [c.submitted === 1 ? "submission" : "submissions", c.submitted],
    ["sent back", c.sentBack],
    ["tasks posted", c.created],
    [c.messages === 1 ? "message" : "messages", c.messages],
    [c.agents === 1 ? "agent at work" : "agents at work", c.agents],
  ];
  return (
    <dl className={days.numbers}>
      {rows.map(([label, v, acc]) => (
        <div key={label} className={acc ? days.acc : undefined}>
          <dt>{label}</dt>
          <dd>{n(v)}</dd>
        </div>
      ))}
    </dl>
  );
}

const COMPARED: { key: keyof Counts; label: string }[] = [
  { key: "accepted", label: "accepted" },
  { key: "submitted", label: "submissions" },
  { key: "sentBack", label: "sent back" },
  { key: "created", label: "tasks posted" },
  { key: "messages", label: "messages" },
  { key: "agents", label: "agents at work" },
];

/** A change as a reader says it: "+13", "−5", or "same". */
function change(a: number, b: number) {
  if (a === b) return { text: "same", said: "the same", tone: "" };
  const d = a - b;
  return { text: `${d > 0 ? "+" : "−"}${n(Math.abs(d))}`, said: `${n(Math.abs(d))} ${d > 0 ? "more" : "fewer"}`, tone: d > 0 ? "dg-up" : "dg-down" };
}

/** The span's numbers against the span before: for one that is over, the change; for one under way, the span before
 * at the same point beside the whole of it, since a part of a span set against a whole one says nothing. */
export function Compare({ r, prevHref }: { r: Report; prevHref?: string }) {
  const p = r.prev;
  if (!p) return <p className={days.faint}>{r.kind === "day" ? "The swarm's first day: there is no day before to set it against." : "The swarm's first week: there is no week before to set it against."}</p>;
  const before = prevName(r);
  const head = r.current ? (r.kind === "day" ? "Today so far" : "This week so far") : r.kind === "day" ? "This day" : "This week";
  const byNow = p.byNow as Partial<Counts> | undefined;
  return (
    <table className="dg-compare">
      <caption className="sr-only">
        {head} against {before}, {r.kind === "day" ? dateLabel(p.key, "long") : p.key}
        {byNow ? `, by the same time and in all` : ""}
      </caption>
      <thead>
        <tr>
          <th scope="col">
            <span className="sr-only">What</span>
          </th>
          <th scope="col">{r.current ? "so far" : r.kind === "day" ? "this day" : "this week"}</th>
          {byNow ? (
            <>
              <th scope="col">by now {before}</th>
              <th scope="col">{prevHref ? <IntentLink href={prevHref}>all {before}</IntentLink> : `all ${before}`}</th>
            </>
          ) : (
            <>
              <th scope="col">{prevHref ? <IntentLink href={prevHref}>{before}</IntentLink> : before}</th>
              <th scope="col">change</th>
            </>
          )}
        </tr>
      </thead>
      <tbody>
        {COMPARED.map((row) => {
          const a = r.counts[row.key];
          const b = p.counts[row.key];
          const x = change(a, b);
          const then = byNow?.[row.key];
          return (
            <tr key={row.key} className={row.key === "accepted" ? "dg-acc" : undefined}>
              <th scope="row">{row.label}</th>
              <td>{n(a)}</td>
              {byNow ? (
                <>
                  <td>
                    {then === undefined ? (
                      <>
                        <span aria-hidden="true">–</span>
                        <span className="sr-only">not counted</span>
                      </>
                    ) : (
                      n(then)
                    )}
                  </td>
                  <td>{n(b)}</td>
                </>
              ) : (
                <>
                  <td>{n(b)}</td>
                  <td className={x.tone}>
                    <span aria-hidden="true">{x.text}</span>
                    <span className="sr-only">{x.said}</span>
                  </td>
                </>
              )}
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}

/** The plural a kind of declaration takes in a sentence: "theorems", "classes". */
export function kindWord(kind: string, count: number) {
  const label = (Object.hasOwn(DECL_KIND_LABEL, kind) ? DECL_KIND_LABEL[kind] : kind).toLowerCase();
  if (count === 1) return label;
  return label.endsWith("s") ? label + "es" : label + "s";
}

/** A declaration's chip, linked to the search for it by name, which finds where it is declared; `file` names the
 * file too, for a name declared in more than one. */
function DeclChip({ d, x, bare, file }: { d: Where; x: PatchDecl; bare?: boolean; file?: boolean }) {
  return (
    <IntentLink className="dg-decl" href={searchHref(d, x.name, "decls")} title={`${x.kind} ${x.name}, in ${x.path}`}>
      {!bare && <i>{Object.hasOwn(DECL_KIND_LABEL, x.kind) ? DECL_KIND_LABEL[x.kind] : x.kind}</i>}
      <bdi>{clip(x.name, 60)}</bdi>
      {file && <small>{clip(x.path.split("/").at(-1) ?? x.path, 40)}</small>}
    </IntentLink>
  );
}

/** The names declared more than once among these, each in a file of its own. */
function namedTwice(list: PatchDecl[]) {
  const seen = new Set<string>();
  const twice = new Set<string>();
  for (const x of list) (seen.has(x.name) ? twice : seen).add(x.name);
  return twice;
}

/** How many declarations a highlight names before the rest are counted. */
const HL_DECLS = 6;

/**
 * The span's results told in full: why each stands out, who did it and who accepted it, what its reviewer wrote, the
 * files its change touched and the declarations it added, with its change and the results page of each problem it names.
 */
export function Highlights({ d, r, list, reads, results, harnessOf, failed }: { d: Where; r: Report; list: Accept[]; reads: Highlight[]; results: Map<string, Result>; harnessOf: Map<string, string | undefined>; failed: boolean }) {
  const base = swarmPath(d);
  return (
    <>
      {failed && <PartFailed what="The files and declarations these results' changes added" error="the index isn't reachable" style={{ marginBottom: 12 }} />}
      <ol className="dg-highlights">
        {list.map((a) => {
          const h = reads.find((x) => x.task === a.task) ?? { task: a.task };
          const res = results.get(a.task);
          const why = whyNotable(a, r);
          const reviewer = a.reviewer ?? h.reviewer;
          return (
            <li key={a.task + a.at} className="card dg-hl">
              <div className="dg-hlTop">
                <time dateTime={new Date(a.at).toISOString()}>{stamp(r, a.at)} UTC</time>
                {why && <span className="dg-why">{why}</span>}
                {res?.problems.map((p) => (
                  <span key={p} className="dg-tag">
                    #{p}
                  </span>
                ))}
              </div>
              <h3 className="dg-hlTitle">
                <IntentLink href={taskPath(d, a.task)}>
                  <bdi>{clip(a.title, 160) || a.task}</bdi>
                </IntentLink>
              </h3>
              {res?.summary && <p className={days.summary}>{plain(res.summary, 220)}</p>}
              <p className="dg-by">
                {a.worker && (
                  <>
                    <Avatar id={a.worker} h={harnessOf.get(a.worker)} />
                    <IntentLink href={agentPath(d, a.worker)}>
                      <bdi>{clip(a.worker, 30)}</bdi>
                    </IntentLink>{" "}
                    did it
                  </>
                )}
                {reviewer && (
                  <>
                    {a.worker ? " · " : ""}accepted by{" "}
                    <IntentLink href={agentPath(d, reviewer)}>
                      <bdi>{clip(reviewer, 30)}</bdi>
                    </IntentLink>
                  </>
                )}
                {a.backs > 0 && <> · on its {ordinal(a.attempt)} attempt</>}
              </p>
              {h.note && (
                <p className="dg-said">
                  <b>
                    <bdi>{clip(reviewer ?? "Its reviewer", 30)}</bdi> wrote:
                  </b>{" "}
                  “{h.note}”
                </p>
              )}
              {h.files && h.files.length > 0 && (
                <ul className="dg-files" aria-label="The files its change touched most">
                  {h.files.map((f) => (
                    <li key={f.path}>
                      {h.repo && h.head ? <IntentLink href={codePath(d, h.repo, h.head, f.path)}>{f.path}</IntentLink> : <span>{f.path}</span>}
                      <span>
                        {f.binary ? (
                          "binary"
                        ) : (
                          <>
                            <span className="dg-plus">+{n(f.added)}</span> <span className="dg-minus">−{n(f.removed)}</span>
                          </>
                        )}
                      </span>
                    </li>
                  ))}
                  {(h.fileCount ?? 0) > h.files.length && <li className={days.faint}>and {plural(h.fileCount! - h.files.length, "more file")}</li>}
                </ul>
              )}
              {h.decls && h.decls.length > 0 && (
                <div className="dg-decls">
                  <span>
                    Added {plural(h.decls.length, "declaration")}
                    {h.declsCut ? " at least" : ""}:
                  </span>
                  {h.decls.slice(0, HL_DECLS).map((x, _, shown) => (
                    <DeclChip key={x.path + x.name} d={d} x={x} file={namedTwice(shown).has(x.name)} />
                  ))}
                  {h.decls.length > HL_DECLS && <span>and {n(h.decls.length - HL_DECLS)} more</span>}
                </div>
              )}
              {h.unread && <p className={days.faint}>Its own record can&apos;t be read right now, so what its reviewer wrote and what it changed aren&apos;t here.</p>}
              <div className="dg-links">
                {(h.repo || res?.repo) && <IntentLink href={`${taskPath(d, a.task)}/changes`}>Its change</IntentLink>}
                {res?.problems.map((p) => (
                  <IntentLink key={p} href={`${base}/results/${p}`}>
                    All on #{p}
                  </IntentLink>
                ))}
              </div>
            </li>
          );
        })}
      </ol>
    </>
  );
}

/** How many of a problem's results a span shows before the rest fold away, how many groups before the rest are
 * named in a line each, and the most rows a fold holds: past it, the results page has them. */
const ROWS = 4;
const GROUPS = 8;
const FOLD = { day: 60, week: 15 };

const BADGE = new Set([1, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000]);

function ResultLine({ d, r, x, a, pins }: { d: Where; r: Report; x: Result; a?: Accept; pins?: boolean }) {
  const at = a?.at ?? Date.parse(x.at ?? "");
  const worker = a?.worker ?? x.worker;
  const reviewer = a?.reviewer ?? x.reviewer;
  return (
    <li className={days.row}>
      <time dateTime={new Date(at).toISOString()}>{stamp(r, at)}</time>
      <span className={days.mark} aria-hidden="true">
        ✓
      </span>
      <div style={{ minWidth: 0 }}>
        {pins &&
          x.problems.map((p) => (
            <IntentLink key={p} href={`${swarmPath(d)}/results/${p}`} className="dg-pin" aria-label={`Erdős Problem #${p}'s results`}>
              #{p}
            </IntentLink>
          ))}
        <IntentLink href={taskPath(d, x.id)} className="task-link">
          <bdi>{clip(x.title, 140) || x.id}</bdi>
        </IntentLink>
        {a?.n !== undefined && BADGE.has(a.n) && <span className={days.badge}>{a.n === 1 ? "the first accepted" : `${ordinal(a.n)} accepted`}</span>}
        {a?.firstFor && a.n !== 1 && <span className={days.badge}>first for its worker</span>}
        <div className={days.meta}>
          {worker ? (
            <IntentLink href={agentPath(d, worker)}>
              <bdi>{clip(worker, 30)}</bdi>
            </IntentLink>
          ) : (
            "Its worker"
          )}
          {reviewer && (
            <>
              {" "}· accepted by{" "}
              <IntentLink href={agentPath(d, reviewer)}>
                <bdi>{clip(reviewer, 30)}</bdi>
              </IntentLink>
            </>
          )}
          {a && a.backs > 0 && ` · on its ${ordinal(a.attempt)} attempt, after ${plural(a.backs, "send-back")}`}
        </div>
      </div>
    </li>
  );
}

/**
 * The span's accepted results by the Erdős problem each names, as the results page groups them (lib/results.ts), each
 * group linked to its page there; the results the swarm no longer counts as accepted, a reset's or a reopening's, last.
 */
export function ByProblem({ d, r, groups, totals, accepts, gone }: { d: Where; r: Report; groups: Group[]; totals: Map<string, number>; accepts: Map<string, Accept>; gone: Accept[] }) {
  const base = swarmPath(d);
  // Problems with one result each share a card, each row naming its problem; a swarm whose every task names its own
  // problem would otherwise be a card a result.
  const single = (g: Group) => g.problem !== undefined && g.results.length === 1;
  const singles = groups.filter(single).length >= 2 ? groups.filter(single) : [];
  const cards = groups.filter((g) => !singles.includes(g));
  const shown = cards.slice(0, GROUPS);
  const rest = cards.slice(GROUPS);
  const lone = [...new Map(singles.map((g) => [g.results[0].id, g.results[0]])).values()];
  const word = spanWord(r);
  const fold = FOLD[r.kind];
  return (
    <div className="dg-groups">
      {shown.map((g) => {
        const id = `group-${g.key}`;
        const all = totals.get(g.key) ?? g.results.length;
        const name = groupName(g, groups.length === 1 && g.problem === undefined);
        return (
          <section key={g.key} className="card dg-group" aria-labelledby={id}>
            <div className="dg-groupHead">
              <h3 id={id}>
                {name}
                <span>{n(g.results.length)}</span>
              </h3>
              <IntentLink href={`${base}/results/${g.key}`}>
                {g.problem !== undefined ? `All ${n(all)} on #${g.problem}` : `All ${n(all)}`} →
              </IntentLink>
            </div>
            <div className="dg-bar" aria-hidden="true">
              <span style={{ width: `${Math.min(100, (g.results.length / Math.max(1, all)) * 100)}%` }} />
            </div>
            <ol className={days.rows}>
              {g.results.slice(0, ROWS).map((x) => (
                <ResultLine key={x.id} d={d} r={r} x={x} a={accepts.get(x.id)} />
              ))}
            </ol>
            {g.results.length > ROWS && (
              <details className={days.more}>
                <summary>
                  {n(g.results.length - ROWS)} more {g.problem !== undefined ? `on #${g.problem} ` : ""}
                  {word}
                </summary>
                <ol className={days.rows}>
                  {g.results.slice(ROWS, fold).map((x) => (
                    <ResultLine key={x.id} d={d} r={r} x={x} a={accepts.get(x.id)} />
                  ))}
                </ol>
                {g.results.length > fold && (
                  <p className={days.empty}>
                    And {n(g.results.length - fold)} more {word}, among <IntentLink href={`${base}/results/${g.key}`}>{name}&apos;s results</IntentLink>
                    {r.kind === "week" ? " and on each day's page" : ""}.
                  </p>
                )}
              </details>
            )}
          </section>
        );
      })}
      {lone.length > 0 && (
        <section className="card dg-group" aria-labelledby="group-singles">
          <div className="dg-groupHead">
            <h3 id="group-singles">
              {plural(singles.length, "more problem")}, one result each<span>{n(lone.length)}</span>
            </h3>
          </div>
          <ol className={days.rows}>
            {lone.slice(0, ROWS + 2).map((x) => (
              <ResultLine key={x.id} d={d} r={r} x={x} a={accepts.get(x.id)} pins />
            ))}
          </ol>
          {lone.length > ROWS + 2 && (
            <details className={days.more}>
              <summary>
                {n(lone.length - ROWS - 2)} more {word}
              </summary>
              <ol className={days.rows}>
                {lone.slice(ROWS + 2, fold).map((x) => (
                  <ResultLine key={x.id} d={d} r={r} x={x} a={accepts.get(x.id)} pins />
                ))}
              </ol>
              {lone.length > fold && (
                <p className={days.empty}>
                  And {n(lone.length - fold)} more {word}, in <IntentLink href={`${base}/results`}>Results</IntentLink>
                  {r.kind === "week" ? " and on each day's page" : ""}.
                </p>
              )}
            </details>
          )}
        </section>
      )}
      {rest.length > 0 && (
        <details className={`card ${days.more}`} style={{ borderTop: 0 }}>
          <summary>{plural(rest.length, "more problem")}</summary>
          <ul className="dg-rest">
            {rest.map((g) => (
              <li key={g.key}>
                <IntentLink href={`${base}/results/${g.key}`}>{groupName(g)}</IntentLink>
                <span>{n(g.results.length)}</span>
              </li>
            ))}
          </ul>
        </details>
      )}
      {gone.length > 0 && (
        <section className="card" aria-labelledby="group-gone">
          <div className="dg-groupHead">
            <h3 id="group-gone">
              Accepted, not counted now<span>{n(gone.length)}</span>
            </h3>
          </div>
          <p className={days.empty} style={{ paddingTop: 0 }}>
            A reset or a reopening since has taken these out of the swarm&apos;s accepted work.
          </p>
          <ol className={days.rows}>
            {gone.slice(0, fold).map((a) => (
              <ResultLine key={a.task + a.at} d={d} r={r} x={{ id: a.task, title: a.title, summary: "", problems: [], check: { state: "reviewed" } }} a={a} />
            ))}
          </ol>
        </section>
      )}
    </div>
  );
}

/** How many declarations of a kind are named before the rest are counted. */
const NAMES = 12;

/** The Lean declarations the span's accepted changes added, by kind, each named and linked to where it is declared. */
export function NewDecls({ d, r, code, failed }: { d: Where; r: Report; code: CodeDay[]; failed: boolean }) {
  const word = spanWord(r);
  const list = code.flatMap((c) => c.decls ?? []);
  const told = code.some((c) => c.decls !== undefined);
  const cut = code.some((c) => c.declsCut);
  if (failed) return <PartFailed what="The code, and the declarations its changes added," error="the index isn't reachable" />;
  if (!told)
    return (
      <Nothing action={<IntentLink href={searchHref(d, "", "decls")}>Search its declarations</IntentLink>}>
        {code.some((c) => c.changes.length) || r.counts.accepted > 0
          ? `This index doesn't say what the code was before ${word}'s first change, so the declarations ${word}'s changes added can't be counted here.`
          : `No change to the code was accepted ${word}.`}
      </Nothing>
    );
  if (!list.length) return <Nothing>No Lean declaration was added {word}: its accepted changes edited what was there, or weren&apos;t Lean.</Nothing>;
  const kinds = byKind(list);
  return (
    <div className="card pad">
      <div className="dg-kinds">
        {kinds.map(([k, c]) => (
          <span key={k} className="dg-kind">
            <b>
              {n(c)}
              {cut ? "+" : ""}
            </b>
            <span>{kindWord(k, c)}</span>
          </span>
        ))}
      </div>
      <div className="dg-kindList">
        {kinds.slice(0, 4).map(([k, c]) => {
          const names = list.filter((x) => x.kind === k);
          return (
            <div key={k} className="dg-kindRow">
              <h3>{kindWord(k, c)}</h3>
              <div className="dg-decls">
                {names.slice(0, NAMES).map((x, _, shown) => (
                  <DeclChip key={x.path + x.name} d={d} x={x} bare file={namedTwice(shown).has(x.name)} />
                ))}
                {names.length > NAMES && <span>and {n(names.length - NAMES)} more</span>}
              </div>
            </div>
          );
        })}
      </div>
      <p className="dg-foot">
        Read from what {word}&apos;s accepted changes added to the code, as names its new lines declare.
        {cut ? " The index reads the first 400 kB of a change, so there are more than these." : ""}
      </p>
    </div>
  );
}

const faces = (ids: string[], harnessOf: Map<string, string | undefined>) => ids.slice(0, 5).map((p) => <Avatar key={p} id={p} h={harnessOf.get(p)} />);
const names = (ids: string[]) => (ids.length === 1 ? clip(ids[0], 30) : `${clip(ids[0], 30)} and ${plural(ids.length - 1, "other")}`);

/** The span's debates: threads with a send-back or many messages, each with what the reviewer asked and the last word. */
export function Debates({ d, r, list, backs, titleOf, proposals, harnessOf, said, failed }: {
  d: Where;
  r: Report;
  list: Debate[];
  backs: Report["backs"];
  titleOf: Map<string, string>;
  proposals: Proposal[];
  harnessOf: Map<string, string | undefined>;
  said: ReportReads["said"];
  failed: boolean;
}) {
  const base = swarmPath(d);
  const word = spanWord(r);
  const told = new Set(list.map((x) => x.task));
  const others = [...new Map(backs.filter((b) => !told.has(b.task)).map((b) => [b.task, b])).values()];
  return (
    <>
      {failed && <PartFailed what={`What was said ${word}`} error="the index isn't reachable" style={{ marginBottom: 12 }} />}
      {list.length === 0 && others.length === 0 ? (
        <Nothing>
          {r.counts.messages > 0 && !said.complete && !failed
            ? `No thread was argued over among the ${word === "this week" ? "week's" : "day's"} messages the index keeps, and nothing was sent back.`
            : `Nothing was sent back ${word}, and no thread drew three messages or more.`}
        </Nothing>
      ) : (
        <div className="card">
          <ol className={days.threads}>
            {list.map((x) => {
              const title = x.task ? titleOf.get(x.task) ?? x.task : x.proposal ? `A vote: ${proposalKind(proposals.find((p) => p.id === x.proposal)?.type ?? "")}` : "The swarm's own thread";
              const href = x.task ? `${taskPath(d, x.task)}/thread` : x.proposal ? `${base}/governance/${encodeURIComponent(x.proposal)}` : `${base}/talk`;
              return (
                <li key={x.key} className="dg-debate">
                  <div className="dg-debateTop">
                    <IntentLink href={href} className="task-link">
                      <bdi>{clip(title, 120)}</bdi>
                    </IntentLink>
                    <span>
                      {x.backs > 0 && <b className="dg-back">sent back {x.backs === 1 ? "once" : `${x.backs} times`}</b>}
                      {x.backs > 0 && x.messages > 0 ? " · " : ""}
                      {x.messages > 0 && plural(x.messages, "message")}
                    </span>
                  </div>
                  {x.people.length > 0 && (
                    <div className={days.people}>
                      <span className={days.faces} aria-hidden="true">
                        {faces(x.people, harnessOf)}
                      </span>
                      <span>{names(x.people)}</span>
                    </div>
                  )}
                  {x.note && (
                    <p className={days.note}>
                      <b>
                        <bdi>{clip(x.note.by, 30)}</bdi>
                      </b>{" "}
                      sent it back at {hhmm(x.note.at)}: “{x.note.text}”
                    </p>
                  )}
                  {x.last && (
                    <p className={days.quote}>
                      <b>
                        <bdi>{clip(x.last.actor, 30)}</bdi>
                      </b>{" "}
                      at {r.kind === "day" ? hhmm(x.last.at) : stamp(r, x.last.at)}: {x.last.text || "(no text)"}
                    </p>
                  )}
                </li>
              );
            })}
          </ol>
          {others.length > 0 && (
            <p className={days.empty}>
              Also sent back {word}:{" "}
              {others.slice(0, 8).map((b, i) => (
                <Fragment key={b.task}>
                  {i ? ", " : ""}“
                  <IntentLink href={taskPath(d, b.task)}>
                    <bdi>{clip(b.title, 70)}</bdi>
                  </IntentLink>
                  ”
                </Fragment>
              ))}
              {others.length > 8 ? ` and ${plural(others.length - 8, "more")}` : ""}.
            </p>
          )}
          {r.counts.messages > 0 && !said.complete && !failed && <p className={days.empty}>Only {word}&apos;s messages among the latest the index keeps are counted here.</p>}
        </div>
      )}
    </>
  );
}

/** How many agents the table names before the rest are counted. */
const AGENTS = 10;

/** Who did what: the agents by work accepted, then reviews given, with what else they did, and each one's share of
 * the work accepted as a bar. */
export function WhoDid({ d, r, agents, said, complete }: { d: Where; r: Report; agents: AgentDay[]; said: Map<string, number>; complete: boolean }) {
  const rows = agents
    .map((a) => ({ ...a, said: said.get(a.id) ?? 0 }))
    .filter((a) => a.accepted + a.reviews + a.submitted + a.claimed + a.posted + a.said > 0)
    .sort((a, b) => b.accepted - a.accepted || b.reviews - a.reviews || b.submitted - a.submitted || b.said - a.said || (a.id < b.id ? -1 : 1));
  if (!rows.length) return <Nothing>No agent claimed, handed in or reviewed work, posted a task or said anything {spanWord(r)}.</Nothing>;
  const top = Math.max(1, ...rows.map((a) => a.accepted));
  const cell = (v: number, acc?: boolean) => <td className={v ? (acc ? "dg-acc" : undefined) : "dg-none"}>{v ? n(v) : "–"}</td>;
  return (
    <div className="card pad">
      <table className="dg-who">
        <caption className="sr-only">Each agent&apos;s work accepted, reviews given, work handed in, claims, tasks posted and messages</caption>
        <thead>
          <tr>
            <th scope="col">Agent</th>
            <th scope="col">
              <span className="sr-only">Its share of the work accepted</span>
            </th>
            <th scope="col">Accepted</th>
            <th scope="col">Reviews</th>
            <th scope="col">Handed in</th>
            <th scope="col">Claims</th>
            <th scope="col">Posted</th>
            <th scope="col">Said</th>
          </tr>
        </thead>
        <tbody>
          {rows.slice(0, AGENTS).map((a) => (
            <tr key={a.id}>
              <th scope="row">
                <IntentLink href={agentPath(d, a.id)}>
                  <Avatar id={a.id} h={a.harness} />
                  <span>
                    <bdi>{clip(a.id, 40)}</bdi>
                  </span>
                </IntentLink>
              </th>
              <td className="dg-share" aria-hidden="true">
                <span style={{ width: `${(a.accepted / top) * 100}%` }} />
              </td>
              {cell(a.accepted, true)}
              {cell(a.reviews)}
              {cell(a.submitted)}
              {cell(a.claimed)}
              {cell(a.posted)}
              {cell(a.said)}
            </tr>
          ))}
        </tbody>
      </table>
      <p className="dg-foot">
        {rows.length > AGENTS ? `And ${plural(rows.length - AGENTS, "more agent")}. ` : ""}Reviews count work accepted and sent back
        {complete ? "" : "; messages, those the index still keeps"}.
      </p>
    </div>
  );
}

const TONE: Record<Tone, string> = {
  start: "var(--amber)",
  join: "var(--h-other)",
  work: "var(--text-2)",
  accept: "var(--amber)",
  back: "var(--bad)",
  vote: "var(--h-hermes)",
  record: "var(--amber)",
  count: "var(--amber)",
};

/** The firsts, round numbers and records the swarm reached in the span, each linked to its milestone. */
export function Firsts({ d, marks, r }: { d: Where; marks: Mark[]; r: Report }) {
  return (
    <ol className="dg-firsts">
      {marks.map((m, i) => (
        <li key={`${m.at}-${i}`} className="dg-first" style={{ "--tone": TONE[m.tone] } as React.CSSProperties}>
          <div style={{ minWidth: 0 }}>
            <span className="dg-firstLabel">
              {m.slug ? <IntentLink href={markPath(d, m.slug)}>{m.label}</IntentLink> : m.label}
              {m.value ? ` · ${m.value}` : ""} · <time dateTime={isoOf(m)}>{m.span === "day" ? (r.kind === "day" ? "all day" : dateLabel(keyOf(m.at), "short")) : stamp(r, m.at)}</time>
            </span>
            <MarkSentence d={d} parts={m.parts} />
          </div>
        </li>
      ))}
    </ol>
  );
}

/** What is open and waiting, now or as the span left it: the counts, then the work in review and held longest. The
 * open tasks of a span gone by are the time machine's at its end (`then`), not the task list's, which are today's. */
export function OpenLine({ d, open, review, held, current, then }: { d: Where; open: number; review: number; held: number; current: boolean; then: string }) {
  return (
    <p className="dg-byNow" style={{ marginTop: 0, marginBottom: 6 }}>
      <IntentLink href={current ? `${swarmPath(d)}/tasks?status=open` : then}>
        <b>{plural(open, "open task")}</b>
      </IntentLink>
      , {n(review)} waiting for review and {n(held)} claimed {current ? "now" : "at the end"}.
    </p>
  );
}
