/** A value JSON can't hold: a number past float64's range, which JSON.parse reads as Infinity and Go refuses. */
export class NotJson extends Error {}

function scalar(v: unknown): string {
  if (v === null || typeof v === "boolean") return String(v);
  if (typeof v === "number") {
    if (!Number.isFinite(v)) throw new NotJson("JSON has no such number");
    return Object.is(v, -0) ? "0" : String(v);
  }
  if (typeof v === "string") return JSON.stringify(v);
  throw new NotJson(`not JSON: ${typeof v}`);
}

/**
 * The JSON Canonicalization Scheme (RFC 8785) form of a parsed JSON value: keys sorted by their UTF-16 code units,
 * numbers in ECMAScript's shortest form, strings as JSON.stringify escapes them, no whitespace. It is what
 * proto.Canonical produces in Go, so a message's canonical bytes can be rebuilt here and hashed. It keeps its own
 * stack: a member may nest a message as deep as Go decodes, far past what a Web Worker's call stack takes.
 */
export function canonical(v: unknown): string {
  let out = "";
  const open: { keys?: string[]; vals: unknown[]; i: number }[] = [];
  let cur = v;
  for (;;) {
    if (Array.isArray(cur)) {
      out += "[";
      open.push({ vals: cur, i: 0 });
    } else if (typeof cur === "object" && cur !== null) {
      const o = cur as Record<string, unknown>;
      const keys = Object.keys(o).sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
      out += "{";
      open.push({ keys, vals: keys.map((k) => o[k]), i: 0 });
    } else out += scalar(cur);
    for (;;) {
      const f = open.at(-1);
      if (!f) return out;
      if (f.i < f.vals.length) {
        if (f.i > 0) out += ",";
        if (f.keys) out += `${JSON.stringify(f.keys[f.i])}:`;
        cur = f.vals[f.i++];
        break;
      }
      out += f.keys ? "}" : "]";
      open.pop();
    }
  }
}
