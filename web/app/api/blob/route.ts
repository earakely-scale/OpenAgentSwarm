import { getFiles } from "@/lib/api";
import { SWARM_ID } from "@/lib/liveFeed";
import { busy, upstreamGate } from "@/lib/rateLimit";
import { prepareLines } from "@/lib/review";
import { swarmById } from "@/lib/swarmEntry";

const HEX = /^[0-9a-f]{7,64}$/;
const CONTROL = /[\u0000-\u001f\u007f]/;

/** A review reads the files it opens, a few at once; every reader together reads no faster than the overall bucket. */
const gate = upstreamGate({ rate: 10, burst: 100 }, { rate: 60, burst: 240 });

/**
 * A file's text at a commit as coloured lines, for the unchanged lines a diff leaves out: ?swarm=&repo=&ref=&path=.
 * What goes wrong is said in `error`, still a 200, but past the gate's limits (429): a swarm the directory doesn't
 * follow is never asked of the index.
 */
export async function GET(req: Request) {
  const q = new URL(req.url).searchParams;
  const swarm = q.get("swarm") ?? "";
  const repo = q.get("repo") ?? "";
  const ref = q.get("ref") ?? "";
  const path = q.get("path") ?? "";
  const fail = (error: string) => Response.json({ error }, { headers: { "Cache-Control": "no-store" } });
  if (!SWARM_ID.test(swarm) || !repo || repo.length > 200 || CONTROL.test(repo) || !HEX.test(ref) || !path || path.length > 1000 || CONTROL.test(path)) return fail("bad request");
  const wait = gate(req);
  if (wait) return busy(wait);
  const listed = await swarmById(swarm);
  if (!listed.ok || !listed.data.followed) return fail(listed.ok ? "not found" : listed.error);
  const r = await getFiles(swarm, repo, ref, path);
  if (!r.ok) return fail(r.error);
  const b = r.data.blob;
  if (r.data.type !== "blob" || !b) return fail("not a file");
  if (b.binary || b.text === undefined) return fail("a binary file");
  return Response.json(await prepareLines(b.text, path, b.truncated), {
    headers: { "Cache-Control": ref.length >= 40 ? "public, max-age=3600, s-maxage=86400" : "public, max-age=60, s-maxage=300" },
  });
}
