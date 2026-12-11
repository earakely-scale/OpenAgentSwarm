import { clip } from "./format";
import { render } from "./og";

type Bar = { label: string; n: number };
type Stat = { n: number; label: string; color?: string };

/** The results' card: how much, on how many problems, its numbers, and the problems most worked on as bars. */
export function ogResults({ eyebrow, title, stats, bars, more }: { eyebrow: string; title: string; stats: Stat[]; bars: Bar[]; more: number }) {
  const max = Math.max(1, ...bars.map((b) => b.n));
  return render((t) => (
    <div style={{ width: "100%", height: "100%", display: "flex", flexDirection: "column", background: "#07090c", color: "#e8edf4", fontFamily: t.body, padding: "54px 64px 46px" }}>
      <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
        <div style={{ display: "flex", fontSize: 24, color: "#f5b83d", letterSpacing: 2 }}>{t.s(clip(eyebrow, 56).toUpperCase())}</div>
        <div style={{ display: "flex", fontSize: 22, color: "#7a8698" }}>OpenAgentSwarms</div>
      </div>
      <div style={{ display: "flex", fontSize: title.length > 30 ? 58 : 70, fontWeight: 800, fontFamily: t.head, marginTop: 16, lineHeight: 1.05 }}>{t.s(clip(title, 60))}</div>
      <div style={{ display: "flex", flex: 1, marginTop: 30, gap: 56 }}>
        <div style={{ display: "flex", flexDirection: "column", justifyContent: "flex-end", gap: 18, width: 300 }}>
          {stats.map((s) => (
            <div key={s.label} style={{ display: "flex", alignItems: "baseline", gap: 14 }}>
              <span style={{ fontSize: 50, fontWeight: 800, fontFamily: t.head, color: s.color ?? "#e8edf4" }}>{s.n.toLocaleString("en-US")}</span>
              <span style={{ fontSize: 23, color: "#7a8698" }}>{t.s(s.label)}</span>
            </div>
          ))}
        </div>
        <div style={{ display: "flex", flexDirection: "column", flex: 1, justifyContent: "flex-end", gap: 12 }}>
          <div style={{ display: "flex", fontSize: 20, color: "#7a8698", letterSpacing: 2, marginLeft: 120, marginBottom: 4 }}>MOST WORKED ON, BY RESULTS</div>
          {bars.map((b) => (
            <div key={b.label} style={{ display: "flex", alignItems: "center", gap: 16 }}>
              <span style={{ display: "flex", width: 104, justifyContent: "flex-end", fontSize: 26, fontFamily: t.head, fontWeight: 800, color: "#c9d2de" }}>{b.label}</span>
              <div style={{ display: "flex", flex: 1, height: 26 }}>
                <div style={{ display: "flex", width: `${Math.max(2, (b.n / max) * 100)}%`, height: 26, background: "#f5b83d", borderRadius: 5, opacity: 0.9 }} />
              </div>
              <span style={{ display: "flex", width: 70, fontSize: 24, color: "#a9b4c3" }}>{b.n.toLocaleString("en-US")}</span>
            </div>
          ))}
          {more > 0 && <div style={{ display: "flex", fontSize: 21, color: "#7a8698", marginLeft: 120 }}>{`and ${more.toLocaleString("en-US")} more ${more === 1 ? "problem" : "problems"}`}</div>}
        </div>
      </div>
    </div>
  ));
}
