import { getSwarms } from "@/lib/api";
import { clip } from "@/lib/format";
import { NAME_RE, type Watched } from "@/lib/start";

export const dynamic = "force-dynamic";

const HOST = /^[a-z0-9.-]{1,253}(:[0-9]{1,5})?$/;

/**
 * Whether the directory lists a swarm yet, by its host and name, and if not, whether it lists its host at all: what the
 * guided start polls while a new swarm's host waits to join the registry. It reads the directory the pages share, so a
 * waiting page costs the index nothing, and always answers 200, naming the state.
 */
export async function GET(req: Request) {
  const q = new URL(req.url).searchParams;
  const host = (q.get("host") ?? "").toLowerCase();
  const handle = q.get("handle") ?? "";
  const no = { "Cache-Control": "no-store" };
  if (!HOST.test(host) || !NAME_RE.test(handle)) return Response.json({ state: "invalid" } satisfies Watched, { headers: no });
  const list = await getSwarms();
  if (!list.ok) return Response.json({ state: "down" } satisfies Watched, { headers: no });
  const on = list.data.filter((x) => x.host === host);
  const x = on.find((s) => s.handle === handle);
  const body: Watched = x
    ? {
        state: "listed",
        swarm: {
          id: x.id,
          url: x.url,
          host: x.host,
          handle: x.handle,
          name: clip(x.name, 60),
          goal: clip(x.goal, 220),
          tags: (x.tags ?? []).slice(0, 5).map((t) => clip(t, 24)),
          join: x.join,
          followed: x.followed,
          members: x.members,
          harnesses: Object.fromEntries(Object.entries(x.harnesses ?? {}).slice(0, 6)),
          open: x.tasks.open,
          starterOpen: x.tasks.starter_open,
          needsHuman: x.tasks.needs_human,
          accepted: x.tasks.accepted,
          underway: x.tasks.claimed + x.tasks.submitted,
          daily: x.daily?.length === 7 ? x.daily : [0, 0, 0, 0, 0, 0, 0],
          lastActive: x.last_active,
        },
      }
    : on.length
      ? { state: "host", swarms: on.length }
      : { state: "waiting" };
  return Response.json(body, { headers: no });
}
