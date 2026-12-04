import { Fragment } from "react";
import { Cmd } from "@/components/Cmd";
import { IntentLink } from "@/components/IntentLink";
import { clip, swarmPath } from "@/lib/format";
import { span, type AreaKey, type Decision, type Health, type Part, type Rec, type Score, type Spark as SparkData, type Tone } from "@/lib/health";
import { agentPath, taskPath } from "@/lib/swarm";
import s from "./Health.module.css";

type Where = { host: string; handle: string };

export const toneClass = (t: Tone) => s[t];
export const TONE_WORD: Record<Tone, string> = { ok: "Healthy", warn: "Watch", bad: "Act now", quiet: "Nothing to measure yet" };
export const AREA_WORD: Record<AreaKey, string> = {
  backlog: "Backlog",
  review: "Review",
  throughput: "Throughput",
  sendbacks: "Send-backs",
  stuck: "Stuck work",
  reviewers: "Reviewers",
  governance: "Votes",
  integrity: "Integrity",
  members: "Members",
};

/** A templated sentence: its tasks, members and proposals as links, every member-written piece escaped by React. */
export function Sentence({ d, parts }: { d: Where; parts: Part[] }) {
  return (
    <>
      {parts.map((p, i) =>
        typeof p === "string" ? (
          <Fragment key={i}>{p}</Fragment>
        ) : "who" in p ? (
          <IntentLink key={i} href={agentPath(d, p.who)}>
            {clip(p.who, 40)}
          </IntentLink>
        ) : "proposal" in p ? (
          <IntentLink key={i} href={`${swarmPath(d)}/governance/${encodeURIComponent(p.proposal)}`}>
            {clip(p.proposal, 24)}
          </IntentLink>
        ) : (
          <Fragment key={i}>
            “<IntentLink href={taskPath(d, p.task)}>{p.title}</IntentLink>”
          </Fragment>
        ),
      )}
    </>
  );
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const WEEKDAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

/** A bucket's key as it reads: "2 Dec 14:00" for an hour, "Wed 2 Dec" for a day, in UTC. */
export function bucketLabel(key: string) {
  const hourly = key.length === 13;
  const t = new Date(hourly ? `${key}:00:00Z` : `${key}T00:00:00Z`);
  const date = `${t.getUTCDate()} ${MONTHS[t.getUTCMonth()]}`;
  return hourly ? `${date} ${key.slice(11)}:00` : `${WEEKDAYS[t.getUTCDay()]} ${date}`;
}

/** A moment as "2 Dec 14:05 UTC". */
export function whenLabel(t: number) {
  const d = new Date(t);
  return `${d.getUTCDate()} ${MONTHS[d.getUTCMonth()]} ${d.toISOString().slice(11, 16)} UTC`;
}

const reads = (spark: SparkData, v: number) => `${spark.before ?? ""}${v}${spark.after}`;

/** A card's series in a strip: bars or a line over time, or each member's share; its threshold dashed across. Inside a
 * card's link it is hidden from screen readers, which read the area's own chart further down. */
export function Spark({ spark, hourly }: { spark: SparkData; hourly: boolean }) {
  const W = 240;
  const H = 34;
  const vals = spark.values;
  const n = vals.length;
  const known = vals.filter((v): v is number => v !== null);
  if (!known.length || (spark.kind === "bars" && !known.some((v) => v > 0))) return null;
  if (spark.byMember) {
    const total = known.reduce((a, b) => a + b, 0) || 1;
    let x = 0;
    return (
      <span className={s.sparkWrap}>
        <svg className={s.spark} viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" aria-hidden="true">
          {known.map((v, i) => {
            const w = (v / total) * W;
            const r = (
              <rect key={i} x={x} y={H / 2 - 6} width={Math.max(0.5, w - 1.5)} height={12} rx={2} fill={spark.color} opacity={Math.max(0.3, 1 - i * 0.22)}>
                <title>{`${spark.labels[i]}: ${reads(spark, v)}, ${Math.round((100 * v) / total)}%`}</title>
              </rect>
            );
            x += w;
            return r;
          })}
        </svg>
        <span className={s.sparkKey} aria-hidden="true">
          each member&apos;s share of the week&apos;s reviews
        </span>
      </span>
    );
  }
  const max = Math.max(1, ...known, spark.threshold ?? 0) * 1.08;
  const y = (v: number) => H - (v / max) * H;
  const gap = n > 30 ? 1 : 2;
  const bw = Math.max(1, (W - gap * (n - 1)) / n);
  const per = hourly ? "hour" : "day";
  return (
    <span className={s.sparkWrap}>
      <svg className={s.spark} viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" aria-hidden="true">
        <line x1="0" x2={W} y1={H} y2={H} stroke="var(--line)" vectorEffect="non-scaling-stroke" />
        {spark.kind === "bars" ? (
          vals.map((v, i) =>
            v === null || v === 0 ? null : (
              <rect key={i} x={i * (bw + gap)} y={y(v)} width={bw} height={H - y(v)} fill={spark.color} opacity={i === n - 1 ? 1 : 0.8}>
                <title>{`${bucketLabel(spark.labels[i])}: ${reads(spark, v)}`}</title>
              </rect>
            ),
          )
        ) : (
          <polyline
            points={vals.map((v, i) => `${(i / Math.max(1, n - 1)) * W},${y(v ?? 0)}`).join(" ")}
            fill="none"
            stroke={spark.color}
            strokeWidth="1.6"
            vectorEffect="non-scaling-stroke"
            strokeLinejoin="round"
          />
        )}
        {spark.threshold !== undefined && (
          <line x1="0" x2={W} y1={y(spark.threshold)} y2={y(spark.threshold)} stroke="var(--text-3)" strokeDasharray="3 3" vectorEffect="non-scaling-stroke" />
        )}
      </svg>
      <span className={s.sparkKey} aria-hidden="true">
        {spark.unit} by {per}
        {spark.mark ? `, dashed at ${spark.mark}` : ""}
      </span>
    </span>
  );
}

/** An area's score: its state in words and colour, its measure, and the line it is scored against. The link holds the
 * area, state and measure, so that is its name; the rule sits outside it and describes it, and the link covers the card. */
export function ScoreCard({ c, hourly }: { c: Score; hourly: boolean }) {
  return (
    <div className={`${s.score} ${toneClass(c.tone)}`}>
      <a href={`#${c.key}`} className={s.scoreLink} aria-describedby={`rule-${c.key}`}>
        <span className={s.scoreHead}>
          <span className={s.label}>{c.label}</span>
          <span className={s.state}>
            <span className={s.dot} aria-hidden="true" />
            {TONE_WORD[c.tone]}
          </span>
        </span>
        <span className={s.figure}>{c.figure}</span>
        <span className={s.caption}>{c.caption}</span>
        {c.spark && <Spark spark={c.spark} hourly={hourly} />}
      </a>
      <p className={s.rule} id={`rule-${c.key}`}>
        {c.rule}.
      </p>
    </div>
  );
}

/** The things to do, most work held up first, each with the commands that do it. */
export function Recs({ d, recs }: { d: Where; recs: Rec[] }) {
  return (
    <ol className={s.recs}>
      {recs.map((r) => (
        <li key={r.key} className={`${s.rec} ${toneClass(r.tone)}`}>
          <p className={s.recTitle}>
            <span className={s.recArea}>
              {AREA_WORD[r.area]}
              <span className={s.hush}>:</span>
            </span>{" "}
            <Sentence d={d} parts={r.title} />
          </p>
          {r.why && (
            <p className={s.why}>
              <Sentence d={d} parts={r.why} />
            </p>
          )}
          {r.steps.length > 0 && (
            <ul className={s.steps}>
              {r.steps.map((x) => (
                <li key={x.cmd}>
                  <span className={s.stepLabel}>{x.label}</span>
                  <Cmd lines={[x.cmd]} name={`Copy: ${x.label}`} />
                </li>
              ))}
            </ul>
          )}
        </li>
      ))}
    </ol>
  );
}

const MIN = 60_000;
const TICKS: [number, string][] = [
  [1, "1 min"],
  [10, "10 min"],
  [60, "1 h"],
  [120, "2 h"],
  [720, "12 h"],
  [2880, "2 days"],
  [10080, "7 days"],
];

/** Every decision of the week as a dot: when it came, and how long its work had waited, on a log scale. The dots are
 * round caps of zero-length strokes, so they stay round however the plot stretches; its labels are text beside it. */
export function DecisionPlot({ decided, now, from, warnMin, badMin }: { decided: Decision[]; now: number; from: number; warnMin: number; badMin: number }) {
  const W = 1000;
  const H = 200;
  const T = 8;
  const B = 10;
  const hi = Math.max(2880, ...decided.map((x) => x.wait / MIN)) * 1.2;
  const lo = 0.5;
  const y = (min: number) => T + (H - T - B) * (1 - (Math.log10(Math.max(lo, min)) - Math.log10(lo)) / (Math.log10(hi) - Math.log10(lo)));
  const x = (t: number) => 6 + ((t - from) / Math.max(1, now - from)) * (W - 12);
  const backs = decided.filter((d) => !d.accepted).length;
  const ticks = TICKS.filter(([m]) => m < hi);
  return (
    <figure className={s.chart}>
      <div className={s.plot}>
        {ticks.map(([m, label]) => (
          <span key={m} className={s.tick} style={{ top: `${(y(m) / H) * 100}%` }} aria-hidden="true">
            {label}
          </span>
        ))}
        <svg
          className={s.plotSvg}
          viewBox={`0 0 ${W} ${H}`}
          preserveAspectRatio="none"
          role="img"
          aria-label={`${decided.length} decisions since ${whenLabel(from)}, ${backs} of them send-backs, each placed by how long its work waited; dashed lines at ${span(warnMin * MIN)} and ${span(badMin * MIN)}`}
        >
          {ticks.map(([m]) => (
            <line
              key={m}
              x1={0}
              x2={W}
              y1={y(m)}
              y2={y(m)}
              stroke={m === warnMin || m === badMin ? "var(--text-3)" : "var(--line)"}
              strokeDasharray={m === warnMin || m === badMin ? "4 4" : undefined}
              vectorEffect="non-scaling-stroke"
            />
          ))}
          {decided.map((dcs, i) => (
            <path
              key={i}
              d={`M${x(dcs.at).toFixed(1)} ${y(dcs.wait / MIN).toFixed(1)}h0`}
              stroke={dcs.accepted ? "var(--amber)" : "var(--bad)"}
              strokeWidth={7}
              strokeLinecap="round"
              vectorEffect="non-scaling-stroke"
              opacity={0.85}
            >
              <title>{`${clip(dcs.title, 80)}: waited ${span(dcs.wait)}${dcs.resubmits ? `, resubmitted ${dcs.resubmits}×` : ""}; ${dcs.accepted ? "accepted" : "sent back"}${dcs.actor ? ` by ${clip(dcs.actor, 30)}` : ""}, ${whenLabel(dcs.at)}`}</title>
            </path>
          ))}
        </svg>
      </div>
      <div className={s.xAxis} aria-hidden="true">
        <span>{whenLabel(from)}</span>
        <span>now</span>
      </div>
      <figcaption className={s.legend}>
        <span>
          <i className={s.round} style={{ background: "var(--amber)" }} />
          accepted {decided.length - backs}
        </span>
        <span>
          <i className={s.round} style={{ background: "var(--bad)" }} />
          sent back {backs}
        </span>
        <span>
          <i className={s.dash} />
          {span(warnMin * MIN)} and {span(badMin * MIN)}
        </span>
        <span>how long each decision&apos;s work waited, on a log scale</span>
      </figcaption>
    </figure>
  );
}

/** Accepted and sent-back work by hour or day, as stacked columns. */
export function FlowBars({ h }: { h: Health }) {
  const W = 1000;
  const H = 120;
  const { accepted, sentBack } = h.throughput;
  const n = accepted.length;
  const gap = n > 30 ? 4 : 8;
  const bw = (W - gap * (n - 1)) / n;
  const peak = Math.max(1, ...accepted.map((a, i) => a + sentBack[i]));
  const total = accepted.reduce((a, b) => a + b, 0);
  const totalBack = sentBack.reduce((a, b) => a + b, 0);
  const per = h.hourly ? "hour" : "day";
  if (!total && !totalBack) return <p className={s.none}>Nothing was accepted or sent back {h.hourly ? "in these hours" : "in these days"}.</p>;
  return (
    <figure className={s.chart}>
      <svg
        className={s.barsSvg}
        viewBox={`0 0 ${W} ${H}`}
        preserveAspectRatio="none"
        role="img"
        aria-label={`Work accepted and sent back by ${per}, ${bucketLabel(h.buckets[0])} to ${bucketLabel(h.buckets[n - 1])} UTC: ${total} accepted, ${totalBack} sent back, at most ${peak} in one ${per}`}
      >
        <line x1="0" x2={W} y1={H} y2={H} stroke="var(--line)" vectorEffect="non-scaling-stroke" />
        {accepted.map((a, i) => {
          const x = i * (bw + gap);
          const ha = (a / peak) * (H - 4);
          const hb = (sentBack[i] / peak) * (H - 4);
          return (
            <g key={h.buckets[i]}>
              <title>{`${bucketLabel(h.buckets[i])} UTC: ${a} accepted, ${sentBack[i]} sent back`}</title>
              <rect x={x} y={0} width={bw} height={H} fill="transparent" />
              {ha > 0 && <rect x={x} y={H - ha} width={bw} height={ha} fill="var(--amber)" />}
              {hb > 0 && <rect x={x} y={H - ha - hb} width={bw} height={hb} fill="var(--bad)" />}
            </g>
          );
        })}
      </svg>
      <div className={s.xAxis} aria-hidden="true">
        <span>{bucketLabel(h.buckets[0])}</span>
        <span>peak {peak} in one {per}</span>
        <span>{h.hourly ? "this hour" : "today"}</span>
      </div>
      <figcaption className={s.legend}>
        <span>
          <i style={{ background: "var(--amber)" }} />
          accepted {total}
        </span>
        <span>
          <i style={{ background: "var(--bad)" }} />
          sent back {totalBack}
        </span>
        <span>by {per}, UTC</span>
      </figcaption>
    </figure>
  );
}

const AGE_COLORS = ["var(--ok)", "var(--h-codex)", "var(--warn)", "var(--bad)"];

/** The open tasks as one bar, split by how long each has been open. */
export function AgeBar({ ages }: { ages: { label: string; n: number }[] }) {
  const total = ages.reduce((a, b) => a + b.n, 0);
  if (!total) return null;
  return (
    <>
      <div className={s.ages} role="img" aria-label={`Open tasks by how long they've been open: ${ages.map((a) => `${a.n} ${a.label}`).join(", ")}`}>
        {ages.map((a, i) =>
          a.n ? (
            <span key={a.label} style={{ flexGrow: a.n, background: AGE_COLORS[i] }} title={`${a.n} open ${a.label}`}>
              {a.n / total >= 0.08 ? a.n : ""}
            </span>
          ) : null,
        )}
      </div>
      <div className={s.agesKey} aria-hidden="true">
        {ages.map((a, i) => (
          <span key={a.label}>
            <i style={{ background: AGE_COLORS[i] }} />
            {a.label} {a.n}
          </span>
        ))}
      </div>
    </>
  );
}

/** A tone as a dot with its word for screen readers. */
export function ToneDot({ tone }: { tone: Tone }) {
  return (
    <span className={`${s.dot} ${toneClass(tone)}`} role="img" aria-label={TONE_WORD[tone]} />
  );
}

