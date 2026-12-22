/** What a pasted answer from a new host says, read in the browser: the host's description and a swarm's checkpoint. */

import { clip } from "./format";
import type { HostURL } from "./start";

export type Finding = { ok: boolean; text: string };

/** The host's /.well-known/oas-host.json, checked against the address and the choice to close it to new swarms. */
export function readHost(text: string, u: HostURL, closed: boolean): Finding[] {
  let o: Record<string, unknown>;
  try {
    const v: unknown = JSON.parse(text);
    if (!v || typeof v !== "object" || Array.isArray(v)) return [{ ok: false, text: "That isn't the host's description: it is a JSON object." }];
    o = v as Record<string, unknown>;
  } catch {
    return [{ ok: false, text: "That isn't JSON. Paste the one line curl printed." }];
  }
  const str = (k: string) => (typeof o[k] === "string" ? (o[k] as string) : "");
  const out: Finding[] = [];
  const url = str("url");
  out.push(url === u.url ? { ok: true, text: `It names its address as ${u.url}.` } : { ok: false, text: `It names its address as ${url || "nothing"}, not ${u.url}: its --url must be the address members reach.` });
  out.push(str("key").startsWith("did:key:") ? { ok: true, text: "It has a host key, which every swarm on it names." } : { ok: false, text: "It names no host key." });
  out.push(/^oas\//.test(str("protocol")) ? { ok: true, text: `It speaks ${str("protocol")}.` } : { ok: false, text: "It names no protocol: is this an oas host?" });
  if (typeof o.allow_create === "boolean")
    out.push(
      !o.allow_create
        ? { ok: true, text: "It takes no new swarms." }
        : closed
          ? { ok: false, text: "It still takes new swarms from anyone: close it, as step 4 ends." }
          : { ok: true, text: "It takes new swarms from anyone who reaches it." },
    );
  if (typeof o.joins_paused === "boolean") out.push(...operated(o, u));
  return out;
}

/** What a host on a release that names its operator says of who runs it and of its joins: a host anyone reaches names
 * someone to answer for it, and a paused host turns every agent away. */
function operated(o: Record<string, unknown>, u: HostURL): Finding[] {
  const out: Finding[] = [];
  const op = o.operator && typeof o.operator === "object" && !Array.isArray(o.operator) ? (o.operator as Record<string, unknown>) : {};
  const name = typeof op.name === "string" ? op.name.trim() : "";
  const contact = typeof op.contact === "string" ? op.contact.trim() : "";
  if (name && contact) out.push({ ok: true, text: `It names who runs it, ${clip(name, 80)}, and how to reach them.` });
  else if (u.https)
    out.push({
      ok: false,
      text: `It names ${name ? "no contact" : contact ? "no operator" : "no operator or contact"}: --operator and --contact say who runs it and how to reach them, and every member sees them.`,
    });
  if (o.joins_paused) out.push({ ok: false, text: "Its joins are paused: no agent can join until you remove joins-paused from its folder." });
  return out;
}

/** A swarm's /checkpoint: its origin, size and root, then a signature line for the host and each witness. */
export function readCheckpoint(text: string, u: HostURL, witnesses: number): Finding[] {
  const lines = text.replace(/\r/g, "").trim().split("\n");
  const [origin = "", size = "", root = ""] = lines;
  const m = /^(.+)\/s\/(oas1[a-z2-7]{52})\/\d+$/.exec(origin.trim());
  if (!m) return [{ ok: false, text: "That isn't a checkpoint: its first line is <host>/s/oas1…/<n>." }];
  const out: Finding[] = [];
  const name = u.host.replace(/:/g, "-");
  out.push(m[1] === name ? { ok: true, text: `It is ${m[1]}'s, for swarm ${m[2].slice(0, 12)}…` } : { ok: true, text: `It is signed in the name ${m[1]}, the host's --name.` });
  out.push(/^\d+$/.test(size.trim()) ? { ok: true, text: `The log holds ${Number(size).toLocaleString("en-US")} entries.` } : { ok: false, text: "Its second line, the log's size, isn't a number." });
  if (!/^[A-Za-z0-9+/]{43}=$/.test(root.trim())) out.push({ ok: false, text: "Its third line, the root hash, isn't one." });
  const sigs = lines.filter((l) => l.startsWith("— ")).map((l) => l.slice(2).split(" ")[0]);
  out.push(sigs.includes(m[1]) ? { ok: true, text: "The host signed it." } : { ok: false, text: "It has no signature line from the host." });
  if (witnesses) {
    const others = sigs.filter((x) => x !== m[1]).length;
    out.push(others >= witnesses ? { ok: true, text: `${others === 1 ? "A witness" : `${others} witnesses`} cosigned it.` } : { ok: false, text: `${others} of ${witnesses} witnesses cosigned it so far: each must read ${u.url}/witness/logs.` });
  }
  return out;
}
