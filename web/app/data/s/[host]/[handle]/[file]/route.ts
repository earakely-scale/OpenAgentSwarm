import { build, datasetOf, toCsv, toJson, toRecord } from "@/lib/datasets";
import { decode, loadSnapshot } from "@/lib/opendata";
import type { SwarmParams } from "@/lib/swarm";
import { spelled } from "@/lib/segment";

/** DATA_REVALIDATE: the files are rebuilt at most hourly, and the CDN keeps each that long. */
export const revalidate = 3600;

export async function generateStaticParams() {
  return [];
}

const plain = (status: number, text: string) =>
  new Response(text + "\n", { status, headers: { "Content-Type": "text/plain; charset=utf-8", "Access-Control-Allow-Origin": "*" } });

/** One of a followed swarm's open data files: a dataset as CSV or JSON, or every dataset in all.json. */
export async function GET(_req: Request, { params }: { params: Promise<SwarmParams & { file: string }> }) {
  const p = await spelled(params);
  const m = /^([a-z]+)\.(csv|json)$/.exec(decode(p.file));
  const ds = m ? datasetOf(m[1]) : undefined;
  if (!m || (!ds && `${m[1]}.${m[2]}` !== "all.json")) return plain(404, "not found");
  const r = await loadSnapshot(decode(p.host), decode(p.handle));
  if (!r.ok) {
    if (r.error === "not found") return plain(404, "no swarm the index follows has this address");
    // Thrown, so the copy served stays the last one that read the swarm.
    throw new Error(`open data: the index isn't answering: ${r.error}`);
  }
  const s = r.data;
  const headers = {
    "Access-Control-Allow-Origin": "*",
    "Last-Modified": new Date(s.at).toUTCString(),
    "Content-Type": m[2] === "csv" ? "text/csv; charset=utf-8; header=present" : "application/json; charset=utf-8",
    "Content-Disposition": `${m[2] === "csv" ? "attachment" : "inline"}; filename="${s.d.handle}-${m[1]}.${m[2]}"`,
  };
  if (!ds) return new Response(toRecord(s), { headers });
  const b = build(ds.id, s);
  if (!b.ok) return plain(404, b.why);
  return new Response(m[2] === "csv" ? toCsv(ds, b.rows) : toJson(ds, s, b), { headers });
}
