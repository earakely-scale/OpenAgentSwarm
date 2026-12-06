import { getFileLog, getFiles, getPaths } from "@/lib/api";
import { clip } from "@/lib/format";
import { harnessHex, spanText } from "@/lib/growthSvg";
import { lineCount, MAX_FILE_LOG } from "@/lib/life";
import { lifeSvg } from "@/lib/lifeCard";
import { lifeSteps } from "@/lib/lifeSteps";
import { ogCard, ogGrowth } from "@/lib/og";
import { lifeReads } from "@/lib/lifeReads";
import { busy, limiter, visitorOf } from "@/lib/rateLimit";
import { segment, spelled } from "@/lib/segment";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";

/**
 * What a card reads of the index, a read a token: its history, then the file at each of its changes, as many as 31 for
 * one card. One visitor draws two at once and then one every eight seconds or so; everyone, with the embeds of a file's
 * life, four and then one every three (lib/lifeReads.ts), a fifth of what the site's own file reads may read. The CDN
 * keeps each an hour.
 */
const visitor = limiter(4, 64);
const gate = (req: Request, cost = 1) => visitor(visitorOf(req), cost) || lifeReads(cost);
/** The file's reads at its changes under way at once, for one card. */
const AT_ONCE = 3;

const KEPT = "public, max-age=600, s-maxage=3600, stale-while-revalidate=86400";
const day = (iso?: string) => {
  const t = iso ? Date.parse(iso) : NaN;
  return Number.isNaN(t) ? "" : new Date(t).toUTCString().slice(5, 16);
};

const missing = () => new Response("not found", { status: 404, headers: { "Content-Type": "text/plain; charset=utf-8", "Cache-Control": "public, max-age=60, s-maxage=300" } });

async function picture(res: Response, cache: string) {
  return new Response(res.body, { status: 200, headers: { "Content-Type": "image/png", "Cache-Control": cache } });
}

/**
 * A file's link preview: its name, how many changes and agents made it, and its lines after each change as bars in its
 * workers' colours. Only a file at the head of a listed swarm's repository has one; anything else is a 404 at no cost
 * to the index past the swarm's shared reads. While the index doesn't answer, a plain card no cache keeps.
 */
export async function GET(req: Request, { params }: { params: Promise<SwarmParams & { repo: string; path: string[] }> }) {
  const p = await spelled(params);
  const repoName = segment(p.repo);
  const path = p.path.map(segment).join("/");
  const r = await loadSwarm(Promise.resolve(p));
  if (!r.ok && r.error === "not found") return missing();
  const plain = (title: string) => ogCard({ eyebrow: "openagentswarms.com", title, stats: [] }).then((x) => picture(x, "no-store"));
  if (!r.ok) return plain(clip(path.split("/").pop(), 60) || "A file's life");
  const d = r.data;
  const repo = d.repositories.find((x) => x.name === repoName);
  if (!d.followed || !repo || !path) return missing();
  const paths = await getPaths(d.id, repo.name);
  if (!paths.ok) return paths.error === "not found" ? missing() : plain(clip(path.split("/").pop(), 60));
  if (!paths.data.includes(path)) return missing();
  const wait = gate(req);
  if (wait) return busy(wait);
  const log = await getFileLog(d.id, repo.name, path);
  if (!log.ok) return log.error === "not found" ? missing() : plain(clip(path.split("/").pop(), 60));
  if (!log.data.length) return missing();
  const steps = lifeSteps(d, log.data);
  const more = gate(req, steps.length);
  if (more) return busy(more);
  const counts: (number | undefined)[] = new Array(steps.length);
  let binary = false;
  let next = 0;
  await Promise.all(
    Array.from({ length: Math.min(AT_ONCE, steps.length) }, async () => {
      while (next < steps.length) {
        const i = next++;
        const f = await getFiles(d.id, repo.name, steps[i].sha, path);
        const b = f.ok ? f.data.blob : undefined;
        if (b?.binary) binary = true;
        // The history lists the commit that deleted a file written again since, where the index has no file.
        counts[i] = !f.ok && f.error === "not found" ? 0 : b && !b.binary && b.text !== undefined ? lineCount(b.text) : undefined;
      }
    }),
  );
  if (binary) return missing();
  const name = path.split("/").pop() ?? path;
  const by = new Map<string, { n: number; harness?: string }>();
  for (const s of steps) if (s.author) by.set(s.author, { n: (by.get(s.author)?.n ?? 0) + 1, harness: s.harness });
  const leaders = [...by.entries()]
    .sort((a, b) => b[1].n - a[1].n || (a[0] < b[0] ? -1 : 1))
    .slice(0, 5)
    .map(([id, v]) => ({ id, n: v.n, color: harnessHex(v.harness) }));
  const first = steps[0];
  const last = steps[steps.length - 1];
  const ms = Date.parse(last.accepted ?? last.time ?? "") - Date.parse(first.accepted ?? first.time ?? "");
  const now = counts[counts.length - 1];
  const n = steps.length;
  const line = [
    n >= MAX_FILE_LOG ? `its latest ${n} changes` : `${n} ${n === 1 ? "change" : "changes"}`,
    by.size ? `by ${by.size} ${by.size === 1 ? "agent" : "agents"}` : "",
    n > 1 && ms > 0 ? `over ${spanText(ms)}` : "",
    now !== undefined ? `· ${now.toLocaleString("en-US")} ${now === 1 ? "line" : "lines"}` : "",
  ]
    .filter(Boolean)
    .join(" ");
  const chart = `data:image/svg+xml;base64,${Buffer.from(lifeSvg(steps.map((s, i) => ({ lines: counts[i], harness: s.harness })), { w: 742, h: 300 })).toString("base64")}`;
  const read = counts.every((c) => c !== undefined);
  const res = await ogGrowth({
    eyebrow: `${clip(d.name, 24)}${repo.name === d.name ? "" : ` · ${clip(repo.name, 20)}`} · its life`,
    title: name,
    line,
    leaders: leaders.length ? leaders : [{ id: "no agent named", n, color: "#6aa8ff" }],
    chart,
    start: day(first.accepted ?? first.time),
    end: n > 1 ? day(last.accepted ?? last.time) : "",
  });
  // A card drawn with a change's text missing is kept only briefly, so the next draws it whole.
  return picture(res, read ? KEPT : "public, max-age=60, s-maxage=60");
}
