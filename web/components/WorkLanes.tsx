import { clip, harness } from "@/lib/format";
import type { Detail, Task } from "@/lib/types";

type Bar = { t: Task; who: string; start: number; submit?: number; end?: number; open: boolean };

/** At most this many tasks are drawn, the latest claimed, so the chart's size stays bounded. */
const MAX_BARS = 300;

/** Who holds a task in the chart: its claimant while claimed (a send-back keeps the old submitter as worker). */
export function holder(t: Task) {
  return t.status === "claimed" ? t.claimant : t.worker || t.claimant;
}

const r1 = (n: number) => Math.round(n * 10) / 10;

/**
 * Who worked on what, when: a lane per agent, a bar per task from its latest claim to its submission (working), then
 * to its acceptance (waiting for review), ending in a dot when accepted. Drawn on the server as SVG; each bar links
 * to its task.
 */
export function WorkLanes({ d, base }: { d: Detail; base: string }) {
  const now = Date.now();
  const bars: Bar[] = [];
  const finite = (iso?: string) => {
    const n = iso ? Date.parse(iso) : NaN;
    return Number.isFinite(n) ? n : undefined;
  };
  for (const t of d.task_list) {
    if (t.status !== "claimed" && t.status !== "submitted" && t.status !== "accepted") continue;
    const who = holder(t);
    const start = finite(t.claimed_at);
    if (!who || start === undefined) continue;
    const submit = t.status !== "claimed" ? finite(t.submitted_at) : undefined;
    const end = t.status === "accepted" ? finite(t.accepted_at) : undefined;
    bars.push({ t, who, start, submit, end, open: end === undefined });
  }
  const all = bars.length;
  bars.sort((a, b) => b.start - a.start).splice(MAX_BARS);
  if (bars.length === 0) return null;
  const count = new Map<string, number>();
  for (const b of bars) count.set(b.who, (count.get(b.who) ?? 0) + 1);
  const lanes = [...count.keys()].sort((a, b) => count.get(b)! - count.get(a)!);
  const lo = Math.min(...bars.map((b) => b.start));
  const hi = Math.max(now, ...bars.map((b) => b.end ?? b.submit ?? b.start));
  const W = 1000;
  const L = 150;
  const ROW = 16;
  const x = (ms: number) => r1(L + ((ms - lo) / Math.max(1, hi - lo)) * (W - L - 12));
  // Tasks an agent held at once go in rows of their own within its lane, so no bar hides another.
  const row = new Map<string, number>();
  const rows = new Map<string, number>();
  for (const who of lanes) {
    const ends: number[] = [];
    for (const b of bars.filter((b) => b.who === who).sort((p, q) => p.start - q.start)) {
      const until = b.end ?? now;
      let r = ends.findIndex((e) => x(e) + 4 <= x(b.start));
      if (r < 0) r = ends.push(until) - 1;
      else ends[r] = until;
      row.set(b.t.id, r);
    }
    rows.set(who, Math.max(1, ends.length));
  }
  const top = new Map<string, number>();
  let y0 = 0;
  for (const who of lanes) {
    top.set(who, y0);
    y0 += rows.get(who)! * ROW + 14;
  }
  const H = y0 + 26;
  const label = (ms: number) => new Date(ms).toISOString().slice(5, 16).replace("T", " ");
  return (
    <figure className="lanes" aria-label={`Who worked on which task, and when${all > bars.length ? `: the latest ${MAX_BARS} claims` : ""}`}>
      <div className="lanes-scroll">
      <svg viewBox={`0 0 ${W} ${H}`}>
        {lanes.map((who, i) => {
          const y = top.get(who)!;
          const lane = rows.get(who)! * ROW + 14;
          const h = harness(d.member_list.find((m) => m.id === who)?.harness);
          return (
            <g key={who}>
              <rect x={0} y={y} width={W} height={lane} fill={i % 2 ? "transparent" : "var(--ink-1)"} />
              <text x={8} y={y + 7 + ROW / 2 + 5} className="lane-name">
                {clip(who, 18)}
              </text>
              <circle cx={L - 14} cy={y + 7 + ROW / 2} r={4} fill={h.color} />
              {bars
                .filter((b) => b.who === who)
                .map((b) => {
                  const mid = y + 7 + row.get(b.t.id)! * ROW + ROW / 2;
                  const s = x(b.start);
                  const sub = b.submit ? x(b.submit) : undefined;
                  const e = b.end ? x(b.end) : x(now);
                  const tip = `${b.t.title}: claimed ${label(b.start)}${b.submit ? `, submitted ${label(b.submit)}` : ""}${b.end ? `, accepted ${label(b.end)}` : ""} (UTC)`;
                  return (
                    <a key={b.t.id} href={`${base}/tasks/${b.t.id}`} aria-labelledby={`lane-${b.t.id}`}>
                      <title id={`lane-${b.t.id}`}>{tip}</title>
                      <rect x={s} y={mid - 5} width={Math.max(3, (sub ?? e) - s)} height={10} rx={3} fill="var(--h-codex)" opacity={0.85} />
                      {sub !== undefined && <rect x={sub} y={mid - 5} width={Math.max(2, e - sub)} height={10} rx={3} fill="var(--h-hermes)" opacity={b.open ? 0.5 : 0.85} />}
                      {b.end !== undefined && <circle cx={e} cy={mid} r={4.5} fill="var(--amber)" />}
                    </a>
                  );
                })}
            </g>
          );
        })}
        <text x={L} y={H - 6} className="axis">
          {label(lo)} UTC
        </text>
        <text x={W - 12} y={H - 6} textAnchor="end" className="axis">
          now
        </text>
      </svg>
      </div>
      <figcaption className="legend">
        <span className="chip">
          <i style={{ background: "var(--h-codex)" }} />
          working, from the claim
        </span>
        <span className="chip">
          <i style={{ background: "var(--h-hermes)" }} />
          waiting for review
        </span>
        <span className="chip">
          <i style={{ background: "var(--amber)", borderRadius: 9 }} />
          accepted
        </span>
        {all > bars.length && (
          <span className="faint" style={{ fontSize: 13.5 }}>
            The latest {MAX_BARS} of {all.toLocaleString("en-US")} claims, from {label(lo)} UTC
          </span>
        )}
      </figcaption>
    </figure>
  );
}
