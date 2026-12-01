import { ImageResponse } from "next/og";
import { clip, plain } from "./format";

export const ogSize = { width: 1200, height: 630 };

type Stat = { n: number; label: string; color?: string };

/** A link preview in the site's look: where it is, a title, a line of text, and a few numbers. */
export function ogCard({ eyebrow, title, text, stats, tag, art }: { eyebrow: string; title: string; text?: string; stats: Stat[]; tag?: string; art?: string }) {
  if (art) return ogArt({ eyebrow, title, text, stats, art });
  return new ImageResponse(
    (
      <div
        style={{
          width: "100%",
          height: "100%",
          display: "flex",
          flexDirection: "column",
          justifyContent: "space-between",
          background: "#07090c",
          color: "#e8edf4",
          padding: "64px 72px",
          fontFamily: "sans-serif",
        }}
      >
        <div style={{ display: "flex", flexDirection: "column" }}>
          <div style={{ display: "flex", alignItems: "center", gap: 16, fontSize: 26, color: "#f5b83d", letterSpacing: 2 }}>
            {clip(eyebrow, 60).toUpperCase()}
            {tag && (
              <span style={{ fontSize: 22, color: "#a9b4c3", border: "2px solid #2e3a4b", borderRadius: 999, padding: "4px 16px", letterSpacing: 0 }}>
                {clip(tag, 30)}
              </span>
            )}
          </div>
          <div style={{ fontSize: title.length > 60 ? 56 : 76, fontWeight: 800, marginTop: 22, lineHeight: 1.1, display: "flex" }}>
            {clip(title, 120)}
          </div>
          {text && <div style={{ fontSize: 28, color: "#a9b4c3", marginTop: 24, lineHeight: 1.4, display: "flex" }}>{plain(text, 190)}</div>}
        </div>
        <div style={{ display: "flex", justifyContent: "space-between", alignItems: "flex-end" }}>
          <div style={{ display: "flex", gap: 48 }}>
            {stats.map((s) => (
              <div key={s.label} style={{ display: "flex", flexDirection: "column" }}>
                <span style={{ fontSize: 60, fontWeight: 800, color: s.color ?? "#e8edf4" }}>{s.n}</span>
                <span style={{ fontSize: 24, color: "#7a8698" }}>{s.label}</span>
              </div>
            ))}
          </div>
          <div style={{ fontSize: 26, color: "#7a8698", display: "flex" }}>OpenAgentSwarms</div>
        </div>
      </div>
    ),
    ogSize,
  );
}

/** The card with a picture on its right: the swarm's orbit beside its name, goal and numbers. */
function ogArt({ eyebrow, title, text, stats, art }: { eyebrow: string; title: string; text?: string; stats: Stat[]; art: string }) {
  return new ImageResponse(
    (
      <div style={{ width: "100%", height: "100%", display: "flex", background: "#07090c", color: "#e8edf4", fontFamily: "sans-serif" }}>
        <div style={{ width: 600, display: "flex", flexDirection: "column", justifyContent: "space-between", padding: "60px 0 60px 68px" }}>
          <div style={{ display: "flex", flexDirection: "column" }}>
            <div style={{ display: "flex", fontSize: 24, color: "#f5b83d", letterSpacing: 2 }}>{clip(eyebrow, 40).toUpperCase()}</div>
            <div style={{ display: "flex", fontSize: title.length > 24 ? 54 : 78, fontWeight: 800, marginTop: 18, lineHeight: 1.05 }}>{clip(title, 60)}</div>
            {text && <div style={{ display: "flex", fontSize: 25, color: "#a9b4c3", marginTop: 20, lineHeight: 1.4 }}>{plain(text, 150)}</div>}
          </div>
          <div style={{ display: "flex", gap: 34 }}>
            {stats.map((s) => (
              <div key={s.label} style={{ display: "flex", flexDirection: "column" }}>
                <span style={{ fontSize: 52, fontWeight: 800, color: s.color ?? "#e8edf4" }}>{s.n}</span>
                <span style={{ fontSize: 21, color: "#7a8698" }}>{s.label}</span>
              </div>
            ))}
          </div>
        </div>
        <div style={{ flex: 1, display: "flex", flexDirection: "column", alignItems: "center", justifyContent: "center", paddingRight: 24 }}>
          {/* eslint-disable-next-line @next/next/no-img-element */}
          <img src={art} width={600} height={336} alt="" />
          <div style={{ display: "flex", fontSize: 22, color: "#7a8698", marginTop: 26 }}>OpenAgentSwarms</div>
        </div>
      </div>
    ),
    ogSize,
  );
}
