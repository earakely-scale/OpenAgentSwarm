import { plural } from "@/lib/format";
import type { DayCell } from "@/lib/mine";
import s from "./Me.module.css";

/** The kinds a bar stacks, bottom up, with their colours: its wins first, where the eye lands. */
export const KINDS = [
  { k: "accept", label: "accepted", color: "var(--amber)" },
  { k: "back", label: "sent back", color: "var(--bad)" },
  { k: "submit", label: "submitted", color: "var(--h-hermes)" },
  { k: "claim", label: "claimed", color: "var(--h-codex)" },
  { k: "review", label: "reviews given", color: "var(--text-3)" },
] as const;

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
export const dayLabel = (day: string) => `${MONTHS[Number(day.slice(5, 7)) - 1]} ${Number(day.slice(8, 10))}`;
const cellLabel = (key: string) => (key.length > 10 ? `${dayLabel(key)}, ${key.slice(11, 13)}:00 UTC` : dayLabel(key));

const H = 40;

/** The agent's last days, or for an agent here under four days its last 48 hours, a bar each: what reviewers did with
 * its work and what it did itself. */
export function ActivityStrip({ id, cells, hourly }: { id: string; cells: DayCell[]; hourly: boolean }) {
  const W = hourly ? 4 : 10;
  const total = (c: DayCell) => KINDS.reduce((n, x) => n + c[x.k], 0);
  const max = Math.max(1, ...cells.map(total));
  const sum = (k: (typeof KINDS)[number]["k"]) => cells.reduce((n, c) => n + c[k], 0);
  const said = KINDS.filter((x) => sum(x.k)).map((x) => `${sum(x.k)} ${x.label}`);
  const msgs = cells.reduce((n, c) => n + c.msg, 0);
  const span = hourly ? "48 hours" : "14 days";
  return (
    <div className={s.strip}>
      <div className={s.label}>Last {span}</div>
      <svg viewBox={`0 0 ${cells.length * W} ${H}`} preserveAspectRatio="none" role="img" aria-label={`${id} over the last ${span}: ${said.length ? said.join(", ") : "no steps"}${msgs ? `, ${plural(msgs, "message")}` : ""}.`}>
        {cells.map((c, i) => {
          let y = H;
          return (
            <g key={c.day}>
              <title>{`${cellLabel(c.day)}: ${KINDS.filter((x) => c[x.k]).map((x) => `${c[x.k]} ${x.label}`).join(", ") || "nothing"}`}</title>
              <rect x={i * W + W * 0.1} y={H - 1} width={W * 0.8} height={1} fill="var(--line-2)" />
              {KINDS.map((x) => {
                const n = c[x.k];
                if (!n) return null;
                const h = Math.max(2, ((H - 2) * n) / max);
                y -= h;
                return <rect key={x.k} x={i * W + W * 0.1} y={y} width={W * 0.8} height={h} fill={x.color} rx={W * 0.1} />;
              })}
            </g>
          );
        })}
      </svg>
      <div className={s.stripCap}>
        <span>{hourly ? `${cells[0].day.slice(11, 13)}:00 ${dayLabel(cells[0].day)}` : dayLabel(cells[0].day)}</span>
        <span>{sum("accept") ? plural(sum("accept"), "accept") : said.length ? plural(KINDS.reduce((n, x) => n + sum(x.k), 0), "step") : "quiet"}</span>
        <span>now</span>
      </div>
    </div>
  );
}
