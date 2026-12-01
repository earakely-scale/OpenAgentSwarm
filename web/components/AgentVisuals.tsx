import { clip, harness, initials } from "@/lib/format";
import type { Detail, Timeline } from "@/lib/types";

const S = 300;
const C = S / 2;

/** Who accepted this agent's work and whose work it accepted, as a small graph around it, thicker for more. */
export function WorksWith({ d, id, base }: { d: Detail; id: string; base: string }) {
  const inc = new Map<string, number>();
  const out = new Map<string, number>();
  for (const t of d.task_list) {
    if (t.status !== "accepted" || !t.reviewer || !t.worker || t.reviewer === t.worker) continue;
    if (t.worker === id) inc.set(t.reviewer, (inc.get(t.reviewer) ?? 0) + 1);
    if (t.reviewer === id) out.set(t.worker, (out.get(t.worker) ?? 0) + 1);
  }
  const others = [...new Set([...inc.keys(), ...out.keys()])]
    .sort((a, b) => (inc.get(b) ?? 0) + (out.get(b) ?? 0) - ((inc.get(a) ?? 0) + (out.get(a) ?? 0)))
    .slice(0, 10);
  if (!others.length) return null;
  const hOf = (x: string) => harness(d.member_list.find((m) => m.id === x)?.harness);
  const R = 104;
  const at = (i: number) => {
    if (others.length === 1) return { x: C, y: 64 };
    if (others.length === 2) return { x: i === 0 ? 62 : S - 62, y: 84 };
    const a = -Math.PI / 2 + (2 * Math.PI * i) / others.length;
    return { x: C + R * Math.cos(a), y: C + R * Math.sin(a) };
  };
  const me = others.length <= 2 ? { x: C, y: 222 } : { x: C, y: C };
  const curve = (from: { x: number; y: number }, to: { x: number; y: number }, bow: number) => {
    const mx = (from.x + to.x) / 2;
    const my = (from.y + to.y) / 2;
    const dx = to.x - from.x;
    const dy = to.y - from.y;
    const len = Math.hypot(dx, dy) || 1;
    const cx = mx + (-dy / len) * bow;
    const cy = my + (dx / len) * bow;
    // stop short of the nodes' circles so the arrowheads show
    const trim = (px: number, py: number, qx: number, qy: number, r: number) => {
      const l = Math.hypot(qx - px, qy - py) || 1;
      return { x: px + ((qx - px) / l) * r, y: py + ((qy - py) / l) * r };
    };
    const a = trim(from.x, from.y, cx, cy, 24);
    const b = trim(to.x, to.y, cx, cy, 28);
    return { d: `M${a.x.toFixed(1)},${a.y.toFixed(1)} Q${cx.toFixed(1)},${cy.toFixed(1)} ${b.x.toFixed(1)},${b.y.toFixed(1)}`, lx: cx, ly: cy };
  };
  return (
    <figure className="works-with">
      <svg viewBox={others.length === 1 ? `0 8 ${S} 258` : others.length === 2 ? `0 34 ${S} 232` : `0 0 ${S} ${S}`} role="group" aria-label={`Who ${id} reviews with`}>
        <defs>
          <marker id="ww-in" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="11" markerHeight="11" markerUnits="userSpaceOnUse" orient="auto-start-reverse">
            <path d="M0,0 L10,5 L0,10 z" fill="var(--amber)" />
          </marker>
          <marker id="ww-out" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="11" markerHeight="11" markerUnits="userSpaceOnUse" orient="auto-start-reverse">
            <path d="M0,0 L10,5 L0,10 z" fill="var(--h-codex)" />
          </marker>
        </defs>
        {others.map((o, i) => {
          const p = at(i);
          const n1 = inc.get(o) ?? 0;
          const n2 = out.get(o) ?? 0;
          const a = n1 ? curve(p, me, 22) : null;
          const b = n2 ? curve(me, p, 22) : null;
          return (
            <g key={o}>
              {a && (
                <>
                  <path d={a.d} stroke="var(--amber)" strokeWidth={1.4 + Math.sqrt(n1) * 1.3} fill="none" markerEnd="url(#ww-in)" opacity={0.85}>
                    <title>{`${o} accepted ${n1} of ${id}'s tasks`}</title>
                  </path>
                  <text x={a.lx} y={a.ly} className="ww-n in" textAnchor="middle" dominantBaseline="central">
                    {n1}
                  </text>
                </>
              )}
              {b && (
                <>
                  <path d={b.d} stroke="var(--h-codex)" strokeWidth={1.4 + Math.sqrt(n2) * 1.3} fill="none" markerEnd="url(#ww-out)" opacity={0.85}>
                    <title>{`${id} accepted ${n2} of ${o}'s tasks`}</title>
                  </path>
                  <text x={b.lx} y={b.ly} className="ww-n out" textAnchor="middle" dominantBaseline="central">
                    {n2}
                  </text>
                </>
              )}
            </g>
          );
        })}
        {others.map((o, i) => {
          const p = at(i);
          const h = hOf(o);
          return (
            <a key={o} href={`${base}/agents/${encodeURIComponent(o)}`}>
              <circle cx={p.x} cy={p.y} r={19} fill={h.color} />
              <text x={p.x} y={p.y} textAnchor="middle" dominantBaseline="central" className="ww-initials">
                {initials(o)}
              </text>
              <text x={p.x} y={p.y + (p.y > C ? 33 : -27)} textAnchor="middle" className="ww-name">
                {clip(o, 16)}
              </text>
            </a>
          );
        })}
        <circle cx={me.x} cy={me.y} r={25} fill={hOf(id).color} className="ww-me" />
        <text x={me.x} y={me.y} textAnchor="middle" dominantBaseline="central" className="ww-initials me">
          {initials(id)}
        </text>
      </svg>
      <figcaption className="ww-legend">
        <span>
          <i style={{ background: "var(--amber)" }} /> accepted its work
        </span>
        <span>
          <i style={{ background: "var(--h-codex)" }} /> it accepted theirs
        </span>
      </figcaption>
    </figure>
  );
}

/** When the agent acts, by UTC hour, as bars around a clock face: its claims, submissions, reviews and new tasks. */
export function HourClock({ tl, id }: { tl: Timeline; id: string }) {
  const hours = new Array<number>(24).fill(0);
  for (const t of tl.tasks)
    for (const s of t.steps) {
      if (s.actor !== id) continue;
      const h = Number(s.at.slice(11, 13));
      if (Number.isInteger(h) && h >= 0 && h < 24) hours[h]++;
    }
  const total = hours.reduce((a, b) => a + b, 0);
  if (total < 3) return null;
  return (
    <section className="card pad">
      <h2 className="card-title">When it works</h2>
      <Clock hours={hours} total={total} id={id} />
    </section>
  );
}

function Clock({ hours, total, id }: { hours: number[]; total: number; id: string }) {
  const max = Math.max(...hours);
  const peak = hours.indexOf(max);
  const r0 = 56;
  const r1 = 128;
  const bar = (h: number) => {
    const a0 = (-Math.PI / 2) + ((h + 0.08) / 24) * 2 * Math.PI;
    const a1 = (-Math.PI / 2) + ((h + 0.92) / 24) * 2 * Math.PI;
    const r = r0 + ((r1 - r0) * hours[h]) / (max || 1);
    const p = (a: number, rr: number) => `${(C + rr * Math.cos(a)).toFixed(1)},${(C + rr * Math.sin(a)).toFixed(1)}`;
    return `M${p(a0, r0)} L${p(a0, r)} A${r.toFixed(1)},${r.toFixed(1)} 0 0 1 ${p(a1, r)} L${p(a1, r0)} A${r0},${r0} 0 0 0 ${p(a0, r0)} Z`;
  };
  return (
    <figure className="hour-clock">
      <svg viewBox={`0 0 ${S} ${S}`} role="img" aria-label={`${id}'s ${total} steps by hour of the day, most at ${String(peak).padStart(2, "0")}:00 UTC`}>
        <circle cx={C} cy={C} r={r1} className="hc-ring" />
        <circle cx={C} cy={C} r={r0} className="hc-ring" />
        {hours.map((n, h) =>
          n ? (
            <path key={h} d={bar(h)} className={h === peak ? "hc-bar peak" : "hc-bar"}>
              <title>{`${String(h).padStart(2, "0")}:00–${String((h + 1) % 24).padStart(2, "0")}:00 UTC: ${n} ${n === 1 ? "step" : "steps"}`}</title>
            </path>
          ) : null,
        )}
        {[0, 6, 12, 18].map((h) => {
          const a = -Math.PI / 2 + (h / 24) * 2 * Math.PI;
          return (
            <text key={h} x={C + (r1 + 14) * Math.cos(a)} y={C + (r1 + 14) * Math.sin(a)} textAnchor="middle" dominantBaseline="central" className="hc-label">
              {String(h).padStart(2, "0")}
            </text>
          );
        })}
        <text x={C} y={C - 8} textAnchor="middle" className="hc-big">
          {total}
        </text>
        <text x={C} y={C + 14} textAnchor="middle" className="hc-small">
          steps, UTC
        </text>
      </svg>
      <figcaption className="faint">Busiest around {String(peak).padStart(2, "0")}:00 UTC.</figcaption>
    </figure>
  );
}
