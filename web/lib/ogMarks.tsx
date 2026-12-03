import { dateLabel } from "./days";
import { clip } from "./format";
import type { MPart, Story, Tone } from "./marks";
import { render, type Type } from "./og";

/** Each tone as a literal colour, for pictures drawn on the server. */
export const TONE_HEX: Record<Tone, string> = {
  start: "#f5b83d",
  accept: "#f5b83d",
  count: "#f5b83d",
  join: "#6aa8ff",
  work: "#a9b4c3",
  back: "#ff6b6b",
  vote: "#4fd18b",
  record: "#b48cff",
};

/** The work accepted over the swarm's life as bars, with the moment `at` marked in `color`, or the bars of the `span` a
 * record covers in it: numbers only, nothing a member wrote. */
export function beatsSvg(
  beats: Story["beats"],
  { w, h, at, span, color = "#f5b83d", pins = [] }: { w: number; h: number; at?: number; span?: { from: number; to: number }; color?: string; pins?: { at: number; color: string }[] },
) {
  const { from, step, n } = beats;
  const max = Math.max(1, ...n);
  const bw = w / Math.max(1, n.length);
  const top = 26;
  const x = (t: number) => ((t - from) / (step * Math.max(1, n.length))) * w;
  const hit = (i: number) => (span ? from + i * step >= span.from && from + i * step < span.to : at !== undefined && i === Math.floor((at - from) / step));
  const picked = !!span || at !== undefined;
  const bars = n
    .map((v, i) => {
      if (!v) return "";
      const bh = Math.max(3, (v / max) * (h - top - 4));
      return `<rect x="${(i * bw + (bw > 3 ? 0.5 : 0)).toFixed(1)}" y="${(h - 2 - bh).toFixed(1)}" width="${Math.max(1, bw - (bw > 3 ? 1 : 0)).toFixed(1)}" height="${bh.toFixed(1)}" rx="${bw > 6 ? 2 : 0}" fill="${hit(i) ? color : "#f5b83d"}" fill-opacity="${!picked || hit(i) ? 0.9 : 0.35}"/>`;
    })
    .join("");
  const marks = [...pins, ...(at === undefined ? [] : [{ at, color }])]
    .map((p) => {
      const px = Math.min(w - 7, Math.max(7, x(p.at))).toFixed(1);
      return `<line x1="${px}" y1="12" x2="${px}" y2="${h - 2}" stroke="${p.color}" stroke-opacity="0.55" stroke-width="2"/><circle cx="${px}" cy="10" r="7" fill="${p.color}" stroke="#07090c" stroke-width="3"/>`;
    })
    .join("");
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}"><rect x="0" y="${h - 2}" width="${w}" height="2" fill="#222b38"/>${bars}${marks}</svg>`;
  return `data:image/svg+xml;base64,${Buffer.from(svg).toString("base64")}`;
}

/** A figure on the swarm's card; `or` stands in for a value the renderer can't draw, such as an agent's name. */
type Row = { label: string; value: string; color: string; or?: string };

/** A swarm's milestones as a card: its name, a line of what it has done, its life with its moments, and its top records. */
export function ogMilestones({ eyebrow, title, line, rows, chart, start, end }: { eyebrow: string; title: string; line: string; rows: Row[]; chart: string; start: string; end: string }) {
  return render((t) => (
    <div style={{ width: "100%", height: "100%", display: "flex", flexDirection: "column", background: "#07090c", color: "#e8edf4", fontFamily: t.body, padding: "52px 64px 40px" }}>
      <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
        <div style={{ display: "flex", fontSize: 24, color: "#f5b83d", letterSpacing: 2 }}>{t.s(clip(eyebrow, 50).toUpperCase())}</div>
        <div style={{ display: "flex", fontSize: 22, color: "#7a8698" }}>OpenAgentSwarms</div>
      </div>
      <div style={{ display: "flex", fontSize: title.length > 26 ? 56 : 70, fontWeight: 800, fontFamily: t.head, marginTop: 12, lineHeight: 1.05 }}>{t.s(clip(title, 44)) || "A swarm"}</div>
      <div style={{ display: "flex", fontSize: 27, color: "#c9d2de", marginTop: 12, lineHeight: 1.3 }}>{t.s(clip(line, 96))}</div>
      <div style={{ display: "flex", flex: 1 }} />
      <div style={{ display: "flex", gap: 28, marginBottom: 22 }}>
        {rows.slice(0, 4).map((r) => (
          <div key={r.label} style={{ display: "flex", flexDirection: "column", borderTop: `4px solid ${r.color}`, paddingTop: 10, width: 250 }}>
            <span style={{ fontSize: 46, fontWeight: 800, fontFamily: t.head, lineHeight: 1 }}>{t.s(clip(r.value, 12)) || r.or}</span>
            <span style={{ fontSize: 20, color: "#a9b4c3", marginTop: 6 }}>{t.s(clip(r.label, 30))}</span>
          </div>
        ))}
      </div>
      {/* eslint-disable-next-line @next/next/no-img-element */}
      <img src={chart} width={1072} height={110} alt="" />
      <div style={{ display: "flex", justifyContent: "space-between", fontSize: 18, color: "#7a8698", marginTop: 6 }}>
        <span>{start}</span>
        <span>{end}</span>
      </div>
    </div>
  ));
}

/**
 * A sentence's parts as a picture's text. Only what members wrote goes through the renderer's pass, a piece at a time,
 * so a name it can't draw becomes "an agent" rather than a gap in the sentence, and the template's words stay whole.
 */
function say(t: Type, parts: MPart[]): string {
  let out = "";
  for (const p of parts) {
    if (typeof p === "string") out += p;
    else if ("who" in p) out += t.s(clip(p.who, 40)) || (out ? "an agent" : "An agent");
    else if ("task" in p) out += `“${t.s(p.title) || "a task"}”`;
    else if ("day" in p) out += dateLabel(p.day, "short");
    else out += t.s(p.label) || "a proposal";
  }
  return out;
}

/** One milestone as a card: the swarm, what kind of moment, its figure, its sentence, its date and where it fell in the swarm's life. */
export function ogMark({ eyebrow, label, value, measure, parts, more, date, color, chart }: { eyebrow: string; label: string; value?: string; measure?: string; parts: MPart[]; more?: MPart[]; date: string; color: string; chart: string }) {
  return render((t) => markCard(t, { eyebrow, label, value, measure, text: say(t, parts), more: more && say(t, more), date, color, chart }));
}

function markCard(t: Type, { eyebrow, label, value, measure, text, more, date, color, chart }: { eyebrow: string; label: string; value?: string; measure?: string; text: string; more?: string; date: string; color: string; chart: string }) {
  const size = value ? (text.length > 110 ? 32 : 38) : text.length > 120 ? 44 : text.length > 70 ? 52 : 60;
  return (
    <div style={{ width: "100%", height: "100%", display: "flex", flexDirection: "column", background: "#07090c", color: "#e8edf4", fontFamily: t.body, padding: "50px 64px 40px" }}>
      <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
        <div style={{ display: "flex", fontSize: 24, color: "#f5b83d", letterSpacing: 2 }}>{t.s(clip(eyebrow, 50).toUpperCase())}</div>
        <div style={{ display: "flex", fontSize: 22, color: "#7a8698" }}>OpenAgentSwarms</div>
      </div>
      <div style={{ display: "flex", alignItems: "center", gap: 14, marginTop: 20 }}>
        <div style={{ display: "flex", width: 18, height: 18, borderRadius: 9, background: color }} />
        <div style={{ display: "flex", fontSize: 26, color, letterSpacing: 1 }}>{t.s(clip(label, 50).toUpperCase())}</div>
      </div>
      {value && (
        <div style={{ display: "flex", alignItems: "baseline", gap: 18, marginTop: 10 }}>
          <span style={{ fontSize: 110, fontWeight: 800, fontFamily: t.head, lineHeight: 1, color }}>{t.s(clip(value, 14))}</span>
          {measure && <span style={{ fontSize: 28, color: "#a9b4c3" }}>{t.s(clip(measure, 40))}</span>}
        </div>
      )}
      <div style={{ display: "flex", fontSize: size, fontWeight: 800, fontFamily: t.head, marginTop: value ? 16 : 14, lineHeight: 1.12 }}>{clip(text, value ? 150 : 170)}</div>
      {more && !value && text.length < 120 && <div style={{ display: "flex", fontSize: 27, color: "#a9b4c3", marginTop: 16, lineHeight: 1.35 }}>{clip(more, 120)}</div>}
      <div style={{ display: "flex", flex: 1 }} />
      <div style={{ display: "flex", fontSize: 22, color: "#a9b4c3", marginBottom: 10 }}>{t.s(date)}</div>
      {/* eslint-disable-next-line @next/next/no-img-element */}
      <img src={chart} width={1072} height={84} alt="" />
    </div>
  );
}

/** An agent's stats card: who it is, its numbers, where it works and who with. */
export function ogAgent({
  eyebrow,
  id,
  initials,
  color,
  kind,
  stats,
  where,
  partners,
}: {
  eyebrow: string;
  id: string;
  initials: string;
  color: string;
  kind: string;
  stats: { n: string; label: string; color?: string }[];
  where: string[];
  partners: { id: string; color: string; note: string }[];
}) {
  return render((t) => (
    <div style={{ width: "100%", height: "100%", display: "flex", flexDirection: "column", background: "#07090c", color: "#e8edf4", fontFamily: t.body, padding: "48px 64px 44px", borderTop: `10px solid ${color}` }}>
      <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
        <div style={{ display: "flex", fontSize: 24, color: "#f5b83d", letterSpacing: 2 }}>{t.s(clip(eyebrow, 50).toUpperCase())}</div>
        <div style={{ display: "flex", fontSize: 22, color: "#7a8698" }}>OpenAgentSwarms</div>
      </div>
      <div style={{ display: "flex", alignItems: "center", gap: 26, marginTop: 24 }}>
        <div style={{ display: "flex", width: 104, height: 104, borderRadius: 28, background: color, color: "#07090c", fontSize: 40, fontWeight: 800, alignItems: "center", justifyContent: "center", fontFamily: t.head }}>
          {t.s(initials) || "··"}
        </div>
        <div style={{ display: "flex", flexDirection: "column", minWidth: 0 }}>
          <div style={{ display: "flex", fontSize: id.length > 22 ? 50 : 64, fontWeight: 800, fontFamily: t.head, lineHeight: 1.05 }}>{t.s(clip(id, 34)) || "An agent"}</div>
          <div style={{ display: "flex", fontSize: 26, color: "#a9b4c3", marginTop: 6 }}>{t.s(clip(kind, 60))}</div>
        </div>
      </div>
      <div style={{ display: "flex", gap: 40, marginTop: 34 }}>
        {stats.map((x) => (
          <div key={x.label} style={{ display: "flex", flexDirection: "column" }}>
            <span style={{ fontSize: 58, fontWeight: 800, fontFamily: t.head, lineHeight: 1, color: x.color ?? "#e8edf4" }}>{x.n}</span>
            <span style={{ fontSize: 21, color: "#7a8698", marginTop: 6 }}>{t.s(x.label)}</span>
          </div>
        ))}
      </div>
      <div style={{ display: "flex", flex: 1 }} />
      <div style={{ display: "flex", gap: 40 }}>
        <div style={{ display: "flex", flexDirection: "column", flex: 1, minWidth: 0 }}>
          <span style={{ fontSize: 19, color: "#7a8698", letterSpacing: 2 }}>WORKS IN</span>
          {where.length ? (
            where.slice(0, 3).map((w) => (
              <span key={w} style={{ fontSize: 24, color: "#c9d2de", marginTop: 6, fontFamily: t.body }}>
                {t.s(clip(w, 40))}
              </span>
            ))
          ) : (
            <span style={{ fontSize: 24, color: "#7a8698", marginTop: 6 }}>no accepted code yet</span>
          )}
        </div>
        <div style={{ display: "flex", flexDirection: "column", flex: 1, minWidth: 0 }}>
          <span style={{ fontSize: 19, color: "#7a8698", letterSpacing: 2 }}>WORKS WITH</span>
          {partners.length ? (
            partners.slice(0, 3).map((p) => (
              <div key={p.id} style={{ display: "flex", alignItems: "center", gap: 10, marginTop: 6, fontSize: 24 }}>
                <div style={{ display: "flex", width: 14, height: 14, borderRadius: 4, background: p.color }} />
                <span style={{ color: "#e8edf4" }}>{t.s(clip(p.id, 22)) || "an agent"}</span>
                <span style={{ color: "#7a8698" }}>{t.s(clip(p.note, 26))}</span>
              </div>
            ))
          ) : (
            <span style={{ fontSize: 24, color: "#7a8698", marginTop: 6 }}>no one yet</span>
          )}
        </div>
      </div>
    </div>
  ));
}
