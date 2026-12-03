"use client";

import { useRouter } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import { IntentLink } from "@/components/IntentLink";
import { fileHref } from "@/lib/findPaths";
import type { SearchHit } from "@/lib/findTypes";
import type { Definition, IntelAnswer, IntelSymbol } from "@/lib/intelTypes";
import { intelLang } from "@/lib/intelTypes";
import { FullName, Kind, Where } from "./parts";
import s from "./GoToDefinition.module.css";

type Swarm = { host: string; handle: string };

/** Whether each swarm's index navigates code, asked once a page. */
const navigates = new Map<string, Promise<boolean>>();

function supported(w: Swarm, repo: string) {
  const key = `${w.host}/${w.handle}/${repo}`;
  let p = navigates.get(key);
  if (!p) {
    const q = new URLSearchParams({ op: "definition", in: `${w.host}/${w.handle}`, repo, name: "_" });
    p = fetch(`/api/intel?${q}`)
      .then((r) => r.json() as Promise<IntelAnswer<Definition>>)
      .then((a) => a.state === "ok")
      .catch(() => false);
    navigates.set(key, p);
  }
  return p;
}

const NAME = /[\p{L}\p{N}_'!?.₀-₉ₐ-ₜᵢ-ᵪ«»]/u;

/**
 * The name a hit's match is in, on the line it is on: the whole of it, dotted, around the matched part. A match that
 * is a whole name comes first, then one inside a longer name.
 */
export function matchedName(h: SearchHit): { name: string; line: number } | undefined {
  let inside: { name: string; line: number } | undefined;
  for (const sn of h.snippets ?? []) {
    for (const [k, l] of sn.lines.entries()) {
      for (const [from, to] of l.ranges ?? []) {
        let a = from;
        let b = to;
        while (a > 0 && NAME.test(l.text[a - 1])) a--;
        while (b < l.text.length && NAME.test(l.text[b])) b++;
        const name = l.text.slice(a, b).replace(/^\.+|[.!?]+$/g, "");
        if (!name || !/\p{L}|_/u.test(name)) continue;
        const whole = l.text.slice(from, to);
        if (name === whole || name.endsWith(`.${whole}`)) return { name, line: sn.line + k };
        inside ??= { name, line: sn.line + k };
      }
    }
  }
  return inside;
}

/**
 * A code hit's way to where the name it matched is declared, read in its scope where the hit shows it. It shows once
 * the swarm's index answers code navigation; several declarations it may mean are offered to pick from.
 */
export function GoToDefinition({ w, h, refSeg }: { w: Swarm; h: SearchHit; refSeg: string }) {
  const router = useRouter();
  const [ok, setOk] = useState(false);
  const [state, setState] = useState<{ kind: "idle" | "busy" | "none" | "local" | "many"; targets?: IntelSymbol[] }>({ kind: "idle" });
  const box = useRef<HTMLSpanElement>(null);
  const repo = h.repo ?? "";
  const at = refSeg === "head" ? matchedName(h) : undefined;
  const lang = h.path ? intelLang(h.path) : undefined;

  useEffect(() => {
    if (!at || !lang || h.match === "definition") return;
    let live = true;
    supported(w, repo).then((v) => live && setOk(v));
    return () => {
      live = false;
    };
  }, [w, repo, at, lang, h.match]);

  useEffect(() => {
    if (state.kind !== "many") return;
    const away = (e: PointerEvent) => !box.current?.contains(e.target as Node) && setState({ kind: "idle" });
    const esc = (e: KeyboardEvent) => e.key === "Escape" && setState({ kind: "idle" });
    document.addEventListener("pointerdown", away);
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("pointerdown", away);
      document.removeEventListener("keydown", esc);
    };
  }, [state.kind]);

  if (!ok || !at) return null;
  const hrefOf = (t: IntelSymbol) => fileHref(w, repo, t.path, t.kind === "module" ? undefined : t.head);
  const go = async () => {
    setState({ kind: "busy" });
    const q = new URLSearchParams({ op: "definition", in: `${w.host}/${w.handle}`, repo, name: at.name, path: h.path ?? "", line: String(at.line) });
    const a = (await fetch(`/api/intel?${q}`)
      .then((r) => r.json())
      .catch(() => ({ state: "down" }))) as IntelAnswer<Definition>;
    if (a.state !== "ok") return setState({ kind: "none" });
    const t = a.data.targets;
    if (a.data.how === "local") return setState({ kind: "local" });
    if (!t.length) return setState({ kind: "none" });
    if (t.length === 1 || a.data.how === "namespace") {
      setState({ kind: "idle" });
      router.push(hrefOf(t[0]));
      return;
    }
    setState({ kind: "many", targets: t });
    requestAnimationFrame(() => box.current?.querySelector<HTMLElement>("a")?.focus());
  };
  return (
    <span className={s.box} ref={box}>
      <button type="button" className={s.go} onClick={go} disabled={state.kind === "busy"} aria-expanded={state.kind === "many" ? true : undefined}>
        Go to definition
        <span className={s.name}>{at.name.split(".").pop()}</span>
      </button>
      <span className={s.said} role="status">
        {state.kind === "none" && "Not declared in this repository"}
        {state.kind === "local" && "A name bound where it is written"}
      </span>
      {state.kind === "many" && (
        <span className={s.menu} role="group" aria-label={`Declarations ${at.name} may mean`}>
          {state.targets!.slice(0, 8).map((t) => (
            <IntentLink key={`${t.path}:${t.head}`} href={hrefOf(t)} className={s.item}>
              <Kind kind={t.kind} />
              <FullName sym={t} />
              <Where sym={t} here="" />
            </IntentLink>
          ))}
        </span>
      )}
    </span>
  );
}
