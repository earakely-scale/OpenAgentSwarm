import { duration, plural } from "@/lib/format";
import type { Timeline } from "@/lib/types";

const W = 900;
const TOP = 58;
const BAR = 190;
const COL = 26;

type Stage = { key: string; label: string; n: number; color: string };

const median = (xs: number[]) => {
  if (!xs.length) return undefined;
  const s = [...xs].sort((a, b) => a - b);
  return s[Math.floor((s.length - 1) / 2)];
};

/** How the swarm's work flows: how many tasks reached each stage, how long each step typically took, and how much was sent back. */
export function WorkFlow({ tl }: { tl: Timeline }) {
  let claimed = 0;
  let submitted = 0;
  let accepted = 0;
  let sentBack = 0;
  let sentTasks = 0;
  const toClaim: number[] = [];
  const toSubmit: number[] = [];
  const toAccept: number[] = [];
  for (const t of tl.tasks) {
    const first = (k: string) => t.steps.find((s) => s.kind === k);
    const c = first("created");
    const cl = first("claimed");
    const sb = first("submitted");
    const ac = first("accepted");
    const lastSub = [...t.steps].reverse().find((s) => s.kind === "submitted");
    if (cl) claimed++;
    if (sb) submitted++;
    if (ac) accepted++;
    const backs = t.steps.filter((s) => s.kind === "sent_back").length;
    sentBack += backs;
    if (backs) sentTasks++;
    const ms = (a?: { at: string }, b?: { at: string }) => (a && b ? (Date.parse(b.at) - Date.parse(a.at)) / 1000 : NaN);
    const d1 = ms(c, cl);
    const d2 = ms(cl, sb);
    const d3 = ms(lastSub, ac);
    if (d1 >= 0) toClaim.push(d1);
    if (d2 >= 0) toSubmit.push(d2);
    if (d3 >= 0) toAccept.push(d3);
  }
  const created = tl.tasks.length;
  if (created < 3) return null;
  const stages: Stage[] = [
    { key: "created", label: "posted", n: created, color: "var(--text-3)" },
    { key: "claimed", label: "claimed", n: claimed, color: "var(--h-codex)" },
    { key: "submitted", label: "submitted", n: submitted, color: "var(--h-hermes)" },
    { key: "accepted", label: "accepted", n: accepted, color: "var(--amber)" },
  ];
  const waits = [median(toClaim), median(toSubmit), median(toAccept)];
  const waitLabel = ["to be claimed", "to submit", "in review"];
  const xs = stages.map((_, i) => 60 + i * ((W - 120 - COL) / (stages.length - 1)));
  const h = (n: number) => Math.max(3, (BAR * n) / created);
  const y0 = (n: number) => TOP + (BAR - h(n)) / 2;
  const band = (i: number) => {
    const a = stages[i];
    const b = stages[i + 1];
    const x1 = xs[i] + COL;
    const x2 = xs[i + 1];
    const mx = (x1 + x2) / 2;
    const at = y0(a.n) + (h(a.n) - h(b.n)) / 2;
    return `M${x1},${at} C${mx},${at} ${mx},${y0(b.n)} ${x2},${y0(b.n)} L${x2},${y0(b.n) + h(b.n)} C${mx},${y0(b.n) + h(b.n)} ${mx},${at + h(b.n)} ${x1},${at + h(b.n)} Z`;
  };
  const loopW = Math.min(h(submitted) * 0.9, 3 + Math.sqrt(sentBack) * 4);
  const loopFrom = xs[2] + COL / 2;
  const loopTo = xs[1] + COL / 2;
  const loopY = TOP + BAR / 2 + Math.max(h(submitted), h(claimed)) / 2 + 8;
  // Tall enough for the full bars and, under them, the loop and its label.
  const H = Math.max(TOP + BAR + 22, sentBack > 0 ? loopY + 32 + loopW / 2 + 28 : 0);
  const fmt = (n?: number) => (n === undefined ? "" : duration(Math.round(n)));
  const share = created ? Math.round((100 * accepted) / created) : 0;
  return (
    <figure className="flow">
      <svg
        viewBox={`0 0 ${W} ${H}`}
        role="img"
        aria-label={`${created} tasks posted, ${claimed} claimed, ${submitted} submitted, ${accepted} accepted; ${plural(sentBack, "submission")} sent back. Typically ${fmt(waits[0])} to be claimed, ${fmt(waits[1])} to submit, ${fmt(waits[2])} in review.`}
      >
        <defs>
          {stages.slice(0, -1).map((a, i) => (
            <linearGradient key={a.key} id={`flow-g${i}`} x1="0" x2="1" y1="0" y2="0">
              <stop offset="0%" stopColor={a.color} stopOpacity="0.32" />
              <stop offset="100%" stopColor={stages[i + 1].color} stopOpacity="0.32" />
            </linearGradient>
          ))}
        </defs>
        {stages.slice(0, -1).map((a, i) => (
          <g key={`band-${a.key}`}>
            <path d={band(i)} fill={`url(#flow-g${i})`} />
            <path d={band(i)} fill="none" className="flow-stream" stroke={stages[i + 1].color} />
            {waits[i] !== undefined && (
              <text x={(xs[i] + COL + xs[i + 1]) / 2} y={TOP + BAR / 2 - Math.max(h(a.n), h(stages[i + 1].n)) / 2 - 12} textAnchor="middle" className="flow-wait">
                {duration(Math.round(waits[i]!))} {waitLabel[i]}
              </text>
            )}
          </g>
        ))}
        {sentBack > 0 && (
          <g className="flow-loop">
            <path
              d={`M${loopFrom},${TOP + BAR / 2 + h(submitted) / 2} C${loopFrom},${loopY + 34} ${loopTo},${loopY + 34} ${loopTo},${TOP + BAR / 2 + h(claimed) / 2}`}
              strokeWidth={loopW}
            />
            <text x={(loopFrom + loopTo) / 2} y={loopY + 32 + loopW / 2 + 16} textAnchor="middle" className="flow-loop-label">
              {plural(sentBack, "submission")} sent back, on {plural(sentTasks, "task")}
            </text>
          </g>
        )}
        {stages.map((s, i) => (
          <g key={s.key}>
            <rect x={xs[i]} y={y0(s.n)} width={COL} height={h(s.n)} rx={5} fill={s.color} />
            <text x={xs[i] + COL / 2} y={TOP - 30} textAnchor="middle" className="flow-n" fill={s.color}>
              {s.n.toLocaleString("en-US")}
            </text>
            <text x={xs[i] + COL / 2} y={TOP - 12} textAnchor="middle" className="flow-label">
              {s.label}
            </text>
          </g>
        ))}
      </svg>
      <figcaption className="faint">
        {share}% of the tasks posted have been accepted so far; the times are medians, from posting to the first claim, from that claim to the first
        submission, and from the last submission to its acceptance.
      </figcaption>
    </figure>
  );
}
