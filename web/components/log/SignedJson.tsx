import s from "./Entry.module.css";

type Tok = { t: "key" | "str" | "num" | "lit" | "punct" | "ws" | "sig"; v: string };

/** How deep the JSON is laid out line by line: anything nested deeper is written as one line, as it was logged. */
const DEEP = 32;

/**
 * The JSON of a message as indented tokens, each a text node React escapes; the signature's value is marked. It keeps
 * its own stack, since a member may nest a message thousands of levels deep, as Go decodes it.
 */
function tokens(root: unknown): Tok[] {
  const out: Tok[] = [];
  const open: { keys?: string[]; vals: unknown[]; i: number; depth: number }[] = [];
  /** The token a value nested past DEEP is written into whole, and the depth of the value that went past it. */
  let flat: { tok: Tok; depth: number } | undefined;
  const put = (t: Tok["t"], v: string) => {
    if (flat) flat.tok.v += v;
    else out.push({ t, v });
  };
  let cur = root;
  let key: string | undefined;
  for (;;) {
    if (typeof cur === "object" && cur !== null) {
      const keys = Array.isArray(cur) ? undefined : Object.keys(cur);
      const vals = keys ? keys.map((k) => (cur as Record<string, unknown>)[k]) : (cur as unknown[]);
      if (!vals.length) put("punct", keys ? "{}" : "[]");
      else {
        if (!flat && open.length >= DEEP) out.push((flat = { tok: { t: "punct", v: "" }, depth: open.length }).tok);
        put("punct", keys ? "{" : "[");
        open.push({ keys, vals, i: 0, depth: open.length });
      }
    } else if (typeof cur === "string") put(key === "sig" ? "sig" : "str", JSON.stringify(cur));
    else put(typeof cur === "number" ? "num" : "lit", String(cur));
    for (;;) {
      const f = open.at(-1);
      if (!f) return out;
      const pad = flat ? "" : "  ".repeat(f.depth);
      if (f.i < f.vals.length) {
        if (f.i > 0) put("punct", ",");
        if (!flat) put("ws", `\n${pad}  `);
        if (f.keys) {
          put("key", JSON.stringify(f.keys[f.i]));
          put("punct", flat ? ":" : ": ");
        }
        key = f.keys?.[f.i];
        cur = f.vals[f.i++];
        break;
      }
      if (!flat) put("ws", `\n${pad}`);
      put("punct", f.keys ? "}" : "]");
      open.pop();
      if (flat?.depth === f.depth) flat = undefined;
    }
  }
}

/** A logged message, pretty-printed: the canonical bytes are what's signed and hashed; this is only a way to read them. */
export function SignedJson({ raw }: { raw: string }) {
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return (
      <pre className={s.json}>
        <code>{raw}</code>
      </pre>
    );
  }
  const out = tokens(parsed);
  return (
    <pre className={s.json} tabIndex={0} aria-label="The signed message, pretty-printed">
      <code>
        {out.map((k, i) => (k.t === "ws" ? k.v : <span key={i} className={s[k.t]}>{k.v}</span>))}
      </code>
    </pre>
  );
}
