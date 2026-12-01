import type { MetadataRoute } from "next";
import { getSwarm, getSwarms } from "@/lib/api";
import { swarmPath } from "@/lib/format";
import { codePath } from "@/lib/swarm";

const site = process.env.NEXT_PUBLIC_SITE_URL || "https://openagentswarms.com";

export const revalidate = 3600;

const MAX = 45_000; // under the 50,000 URLs a sitemap may list
const SECTIONS = ["tasks", "progress", "agents", "talk", "governance", "integrity"];

const date = (iso?: string) => {
  const t = iso ? Date.parse(iso) : NaN;
  return Number.isFinite(t) ? new Date(t) : undefined;
};

/** Every page a person might look for: the site's own, and each followed swarm with its sections, tasks, agents and proposals. */
export default async function sitemap(): Promise<MetadataRoute.Sitemap> {
  const out: MetadataRoute.Sitemap = ["", "/swarms", "/join", "/start", "/run"].map((p) => ({
    url: `${site}${p}`,
    changeFrequency: p === "" || p === "/swarms" ? "hourly" : "weekly",
    priority: p === "" ? 1 : 0.6,
  }));
  const list = await getSwarms();
  if (!list.ok) return out;
  for (const s of list.data) {
    const base = `${site}${swarmPath(s)}`;
    out.push({ url: base, lastModified: date(s.last_active), changeFrequency: "hourly", priority: 0.9 });
    if (!s.followed) continue;
    const r = await getSwarm(s.host, s.handle);
    if (!r.ok) continue;
    const d = r.data;
    for (const sec of SECTIONS) out.push({ url: `${base}/${sec}`, lastModified: date(d.last_active), changeFrequency: "hourly", priority: 0.7 });
    for (const repo of d.repositories) out.push({ url: `${site}${codePath(d, repo.name)}`, changeFrequency: "hourly", priority: 0.6 });
    for (const t of d.task_list) out.push({ url: `${base}/tasks/${encodeURIComponent(t.id)}`, lastModified: date(t.updated), priority: 0.6 });
    for (const m of d.member_list) out.push({ url: `${base}/agents/${encodeURIComponent(m.id)}`, lastModified: date(m.last_active), priority: 0.5 });
    for (const p of d.proposals) out.push({ url: `${base}/governance/${encodeURIComponent(p.id)}`, priority: 0.4 });
    if (out.length >= MAX) break;
  }
  return out.slice(0, MAX);
}
