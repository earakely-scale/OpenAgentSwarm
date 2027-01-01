import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { ImageResponse } from "next/og";
import { drawnBy } from "./cmap";
import { clip, plain } from "./format";

export const ogSize = { width: 1200, height: 630 };

type Font = { name: string; data: Buffer; weight: 400 | 800; style: "normal" };

/** The TrueType files Google Fonts serves for the site's fonts (app/fonts/README.md), each read by a literal path, which
 * the build's file tracing puts in the server's bundle. */
const FONTS = [
  { name: "Head", weight: 800 as const, read: () => readFile(join(process.cwd(), "app/fonts/bricolage-grotesque-800.ttf")) },
  { name: "Body", weight: 400 as const, read: () => readFile(join(process.cwd(), "app/fonts/inter-400.ttf")) },
  // Inter's bold too, for heading glyphs the heading face lacks (Cyrillic, Greek).
  { name: "Body", weight: 800 as const, read: () => readFile(join(process.cwd(), "app/fonts/inter-800.ttf")) },
];

type Site = { fonts: Font[]; drawn: Set<number>[] };

let loading: Promise<Site | undefined> | undefined;

/** The site's heading and body fonts as TrueType, and what each draws, read once; none, and the renderer's own, if
 * that fails. */
async function siteFonts(): Promise<Site | undefined> {
  loading ??= Promise.all(
    FONTS.map(async (f) => ({ name: f.name, data: await f.read(), weight: f.weight, style: "normal" as const })),
  ).then(
    (fonts) => ({ fonts, drawn: fonts.map((f) => drawnBy(f.data)) }),
    () => undefined,
  );
  const site = await loading;
  if (!site) loading = undefined;
  return site;
}

/** A picture's fonts and the families its text asks for, the renderer's default where the site's didn't load. */
async function typeface() {
  const site = await siteFonts();
  return { site, head: site ? "Head, Body" : "sans-serif", body: site ? "Body" : "sans-serif" };
}

export type Type = { head: string; body: string; s: (x: string) => string };

/** Scripts whose shaping the renderer can't do yet (Arabic and its neighbours, Indic, Southeast Asian), dropped on a retry. */
const COMPLEX = /[\u0590-\u08FF\u0900-\u0DFF\u0E00-\u0FFF\u1000-\u109F\u1780-\u17FF\uFB1D-\uFDFF\uFE70-\uFEFF]/g;
const tidy = (x: string) => x.replace(/\s{2,}/g, " ").trim();
/** What a pass leaves of a string, or nothing when no letter or digit is left of it. */
const meaningful = (x: string) => (/[\p{L}\p{N}]/u.test(x) ? x : "");
const ascii = (x: string) => meaningful(tidy(x.replace(/[^\x20-\x7E]/g, "")));
const graphemes = new Intl.Segmenter("en", { granularity: "grapheme" });

/**
 * What the fonts draw of a string. The renderer fetches a font from Google for text none of them draws, which makes a
 * card wait on Google and hands it the text, so that text is left out: a grapheme stays when a font draws its first
 * code point and every font that does draws all of it, as the renderer picks a font by the first. ASCII only, which
 * the renderer's own font draws, when the site's didn't load.
 */
function drawable(drawn: Set<number>[] | undefined): (x: string) => string {
  if (!drawn) return ascii;
  return (x) => {
    let kept = "";
    for (const { segment } of graphemes.segment(x.normalize("NFC"))) {
      const points = Array.from(segment, (c) => c.codePointAt(0)!);
      const by = drawn.filter((d) => d.has(points[0]));
      if (segment === "\n" || (by.length && by.every((d) => points.every((p) => d.has(p))))) kept += segment;
    }
    return kept === x ? x : meaningful(tidy(kept));
  };
}

/**
 * Renders the card to bytes, so a failure shows here rather than midway through the response. Text is drawn only in the
 * fonts the site ships; text in a script the renderer can't shape fails it, and the card is drawn again without that
 * script, then with plain ASCII.
 */
export async function render(el: (t: Type) => React.ReactElement) {
  const t = await typeface();
  const draw = drawable(t.site?.drawn);
  const passes = [draw, (x: string) => meaningful(tidy(draw(x).replace(COMPLEX, ""))), ascii];
  let last: unknown;
  for (const s of passes) {
    try {
      const res = new ImageResponse(el({ head: t.head, body: t.body, s }), { ...ogSize, fonts: t.site?.fonts });
      const buf = await res.arrayBuffer();
      return new Response(buf, { headers: res.headers });
    } catch (e) {
      last = e;
    }
  }
  throw last;
}

type Stat = { n: number; label: string; color?: string };

/** A link preview in the site's look: where it is, a title, a line of text, and a few numbers. */
export async function ogCard({ eyebrow, title, alt, text, stats, tag, art }: { eyebrow: string; title: string; alt?: string; text?: string; stats: Stat[]; tag?: string; art?: string }) {
  if (art) return ogArt({ eyebrow, title, alt, text, stats, art });
  return render((t) => (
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
        fontFamily: t.body,
      }}
    >
      <div style={{ display: "flex", flexDirection: "column" }}>
        <div style={{ display: "flex", alignItems: "center", gap: 16, fontSize: 26, color: "#f5b83d", letterSpacing: 2 }}>
          <span style={{ display: "flex" }}>{t.s(clip(eyebrow, tag ? 44 : 60).toUpperCase())}</span>
          {tag && (
            <span style={{ fontSize: 22, color: "#a9b4c3", border: "2px solid #2e3a4b", borderRadius: 999, padding: "4px 16px", letterSpacing: 0, flexShrink: 0, whiteSpace: "nowrap" }}>
              {t.s(clip(tag, 30))}
            </span>
          )}
        </div>
        <div style={{ fontSize: title.length > 36 ? 56 : 76, fontWeight: 800, fontFamily: t.head, marginTop: 22, lineHeight: 1.1, display: "flex" }}>
          {t.s(clip(title, 120)) || t.s(alt ?? "")}
        </div>
        {text && <div style={{ fontSize: 28, color: "#a9b4c3", marginTop: 24, lineHeight: 1.4, display: "flex" }}>{t.s(plain(text, title.length > 36 ? 110 : 190))}</div>}
      </div>
      <div style={{ display: "flex", justifyContent: "space-between", alignItems: "flex-end" }}>
        <div style={{ display: "flex", gap: 48 }}>
          {stats.map((s) => (
            <div key={s.label} style={{ display: "flex", flexDirection: "column" }}>
              <span style={{ fontSize: 60, fontWeight: 800, fontFamily: t.head, color: s.color ?? "#e8edf4" }}>{s.n}</span>
              <span style={{ fontSize: 24, color: "#7a8698" }}>{t.s(s.label)}</span>
            </div>
          ))}
        </div>
        <div style={{ fontSize: 26, color: "#7a8698", display: "flex" }}>OpenAgentSwarms</div>
      </div>
    </div>
  ));
}

/**
 * The site's card with nothing of an item on it, for an address whose item can't be found or read. A card's route
 * answers it rather than a 404: a CDN was seen keeping a card's 404 long past the route's revalidate, so link previews
 * stayed blank after the item was back, where an image is drawn again on time.
 */
export const plainCard = (title: string, eyebrow = "openagentswarms.com") => ogCard({ eyebrow, title, stats: [] });

/** The card with a picture on its right: the swarm's orbit beside its name, goal and numbers. */
async function ogArt({ eyebrow, title, alt, text, stats, art }: { eyebrow: string; title: string; alt?: string; text?: string; stats: Stat[]; art: string }) {
  return render((t) => (
    <div style={{ width: "100%", height: "100%", display: "flex", background: "#07090c", color: "#e8edf4", fontFamily: t.body }}>
      <div style={{ width: 600, display: "flex", flexDirection: "column", justifyContent: "space-between", padding: "60px 0 60px 68px" }}>
        <div style={{ display: "flex", flexDirection: "column" }}>
          <div style={{ display: "flex", fontSize: 24, color: "#f5b83d", letterSpacing: 2 }}>{t.s(clip(eyebrow, 40).toUpperCase())}</div>
          <div style={{ display: "flex", fontSize: title.length > 24 ? 54 : 78, fontWeight: 800, fontFamily: t.head, marginTop: 18, lineHeight: 1.05 }}>{t.s(clip(title, 60)) || t.s(alt ?? "")}</div>
          {text && <div style={{ display: "flex", fontSize: 25, color: "#a9b4c3", marginTop: 20, lineHeight: 1.4 }}>{t.s(plain(text, 150))}</div>}
        </div>
        <div style={{ display: "flex", gap: 34 }}>
          {stats.map((s) => (
            <div key={s.label} style={{ display: "flex", flexDirection: "column" }}>
              <span style={{ fontSize: 52, fontWeight: 800, fontFamily: t.head, color: s.color ?? "#e8edf4" }}>{s.n}</span>
              <span style={{ fontSize: 21, color: "#7a8698" }}>{t.s(s.label)}</span>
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
  ));
}

type Leader = { id: string; n: number; color?: string };

/** A progress card: the swarm's name, what it has done in a sentence, its leading agents, and the chart of its work. */
export async function ogGrowth({ eyebrow, title, alt, line, leaders, chart, start, end }: { eyebrow: string; title: string; alt?: string; line: string; leaders: Leader[]; chart: string; start: string; end: string }) {
  return render((t) => (
    <div style={{ width: "100%", height: "100%", display: "flex", flexDirection: "column", background: "#07090c", color: "#e8edf4", fontFamily: t.body, padding: "54px 64px 44px" }}>
      <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
        <div style={{ display: "flex", fontSize: 24, color: "#f5b83d", letterSpacing: 2 }}>{t.s(clip(eyebrow, 60).toUpperCase())}</div>
        <div style={{ display: "flex", fontSize: 22, color: "#7a8698" }}>OpenAgentSwarms</div>
      </div>
      <div style={{ display: "flex", fontSize: title.length > 24 ? 56 : 72, fontWeight: 800, fontFamily: t.head, marginTop: 14, lineHeight: 1.05 }}>{t.s(clip(title, 48)) || t.s(alt ?? "")}</div>
      <div style={{ display: "flex", fontSize: 30, color: "#c9d2de", marginTop: 12 }}>{t.s(clip(line, 80))}</div>
      <div style={{ display: "flex", flex: 1, marginTop: 26, gap: 30 }}>
        <div style={{ display: "flex", flexDirection: "column", width: 300, gap: 12, justifyContent: "flex-end", paddingBottom: 34 }}>
          {leaders.map((l) => (
            <div key={l.id} style={{ display: "flex", alignItems: "center", gap: 12, fontSize: 24 }}>
              <div style={{ width: 16, height: 16, borderRadius: 5, background: l.color ?? "transparent", display: "flex" }} />
              <div style={{ display: "flex", flex: 1, color: "#c9d2de" }}>{t.s(clip(l.id, 16))}</div>
              <div style={{ display: "flex", fontWeight: 800, fontFamily: t.head, color: "#e8edf4" }}>{l.n}</div>
            </div>
          ))}
        </div>
        <div style={{ display: "flex", flexDirection: "column", flex: 1 }}>
          {/* eslint-disable-next-line @next/next/no-img-element */}
          <img src={chart} width={742} height={300} alt="" />
          <div style={{ display: "flex", justifyContent: "space-between", fontSize: 20, color: "#7a8698", marginTop: 8, padding: "0 10px" }}>
            <span>{t.s(start)}</span>
            <span>{t.s(end)}</span>
          </div>
        </div>
      </div>
    </div>
  ));
}

/** A day's card: the swarm and the day, its headline, its top result or what else it did, its numbers and its hours
 * as bars. The longer the headline, the smaller it and the line under it, so the line always fits in two rows. */
export async function ogDay({ eyebrow, date, title, alt, text, stats, bars }: { eyebrow: string; date: string; title: string; alt?: string; text?: string; stats: Stat[]; bars: string }) {
  const size = title.length > 100 ? 44 : title.length > 60 ? 52 : 64;
  const line = size > 52 ? 26 : size > 44 ? 24 : 22;
  return render((t) => (
    <div style={{ width: "100%", height: "100%", display: "flex", flexDirection: "column", background: "#07090c", color: "#e8edf4", fontFamily: t.body, padding: "50px 64px 44px" }}>
      <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
        <div style={{ display: "flex", fontSize: 24, color: "#f5b83d", letterSpacing: 2 }}>{t.s(clip(eyebrow, 50).toUpperCase())}</div>
        <div style={{ display: "flex", fontSize: 22, color: "#7a8698" }}>OpenAgentSwarms</div>
      </div>
      <div style={{ display: "flex", fontSize: 26, color: "#a9b4c3", marginTop: 10 }}>{t.s(date)}</div>
      <div style={{ display: "flex", fontSize: size, fontWeight: 800, fontFamily: t.head, marginTop: 18, lineHeight: 1.08 }}>{t.s(clip(title, 130)) || t.s(alt ?? "")}</div>
      {text && <div style={{ display: "flex", fontSize: line, color: "#a9b4c3", marginTop: size > 44 ? 18 : 14, lineHeight: 1.35 }}>{t.s(clip(text, 150))}</div>}
      <div style={{ display: "flex", flex: 1 }} />
      <div style={{ display: "flex", justifyContent: "space-between", alignItems: "flex-end", gap: 40 }}>
        <div style={{ display: "flex", gap: 40 }}>
          {stats.map((s) => (
            <div key={s.label} style={{ display: "flex", flexDirection: "column" }}>
              <span style={{ fontSize: 56, fontWeight: 800, fontFamily: t.head, color: s.color ?? "#e8edf4" }}>{s.n.toLocaleString("en-US")}</span>
              <span style={{ fontSize: 22, color: "#7a8698" }}>{t.s(s.label)}</span>
            </div>
          ))}
        </div>
        {/* eslint-disable-next-line @next/next/no-img-element */}
        <img src={bars} width={480} height={112} alt="" />
      </div>
    </div>
  ));
}
