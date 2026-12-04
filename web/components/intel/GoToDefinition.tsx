"use client";

import { useRouter } from "next/navigation";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { IntentLink } from "@/components/IntentLink";
import { fileHref } from "@/lib/findPaths";
import type { SearchHit } from "@/lib/findTypes";
import { askIntel } from "@/lib/intelAsk";
import { byKeyboard, noteKeyJump } from "@/lib/intelJump";
import type { Definition, IntelAnswer, IntelSymbol } from "@/lib/intelTypes";
import { intelLang } from "@/lib/intelTypes";
import { FullName, Kind, Where } from "./parts";
import s from "./GoToDefinition.module.css";

type Swarm = { host: string; handle: string };

/**
 * Whether the repository declares anything a name's last part may be, asked once a page for each: an index from
 * before code navigation, or one that can't answer, offers no way to a definition.
 */
const declared = new Map<string, Promise<boolean>>();

function declares(w: Swarm, repo: string, name: string) {
  const last = name.split(".").pop() ?? name;
  const key = `${w.host}\n${w.handle}\n${repo}\n${last}`;
  let p = declared.get(key);
  if (!p) {
    const q = new URLSearchParams({ op: "definition", in: `${w.host}/${w.handle}`, repo, name: last });
    p = askIntel<Definition>(q)
      .then((a) => a.state === "ok" && a.data.targets.length > 0)
      .catch(() => false);
    declared.set(key, p);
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
 * the hit is near the screen and the swarm's index says the repository declares something of that name; several
 * declarations it may mean are offered to pick from.
 */
export function GoToDefinition({ w, h, refSeg }: { w: Swarm; h: SearchHit; refSeg: string }) {
  const router = useRouter();
  const [ok, setOk] = useState(false);
  const [state, setState] = useState<{ kind: "idle" | "busy" | "none" | "local" | "down" | "many"; targets?: IntelSymbol[] }>({ kind: "idle" });
  const box = useRef<HTMLSpanElement>(null);
  const menu = useRef<HTMLSpanElement>(null);
  const repo = h.repo ?? "";
  const at = refSeg === "head" ? matchedName(h) : undefined;
  const name = at?.name;
  const lang = h.path ? intelLang(h.path) : undefined;

  useEffect(() => {
    const el = box.current;
    if (!name || !lang || h.match === "definition" || !el) return;
    let live = true;
    const seen = new IntersectionObserver(
      (es) => {
        if (!es.some((e) => e.isIntersecting)) return;
        seen.disconnect();
        declares(w, repo, name).then((v) => live && setOk(v));
      },
      { rootMargin: "300px 0px" },
    );
    seen.observe(el);
    return () => {
      live = false;
      seen.disconnect();
    };
  }, [w, repo, name, lang, h.match]);

  // The choices stay on the screen: under the button, its right edge on the button's, moved in where that would cross
  // the screen's edge, as on a phone.
  useLayoutEffect(() => {
    if (state.kind !== "many") return;
    const place = () => {
      const m = menu.current;
      const b = box.current;
      if (!m || !b) return;
      const edge = parseFloat(getComputedStyle(m).getPropertyValue("--gutter")) || 16;
      const r = b.getBoundingClientRect();
      const width = m.offsetWidth;
      const left = Math.max(edge, Math.min(r.right - width, document.documentElement.clientWidth - edge - width));
      m.style.left = `${left - r.left}px`;
    };
    place();
    addEventListener("resize", place);
    return () => removeEventListener("resize", place);
  }, [state.kind]);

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

  if (!at || !lang) return null;
  if (!ok) return <span className={s.probe} ref={box} aria-hidden="true" />;
  const lineOf = (t: IntelSymbol) => (t.kind === "module" ? undefined : t.head);
  const hrefOf = (t: IntelSymbol) => fileHref(w, repo, t.path, lineOf(t));
  const went = (t: IntelSymbol, key: boolean) => key && noteKeyJump(w.host, w.handle, repo, t.path, lineOf(t));
  const go = async (e: React.MouseEvent) => {
    if (state.kind === "busy") return;
    const key = byKeyboard(e.nativeEvent);
    setState({ kind: "busy" });
    const q = new URLSearchParams({ op: "definition", in: `${w.host}/${w.handle}`, repo, name: at.name, path: h.path ?? "", line: String(at.line) });
    const a: IntelAnswer<Definition> = await askIntel<Definition>(q).catch(() => ({ state: "down" }));
    if (a.state !== "ok") return setState({ kind: "down" });
    const t = a.data.targets;
    if (a.data.how === "local") return setState({ kind: "local" });
    if (!t.length) return setState({ kind: "none" });
    if (t.length === 1 || a.data.how === "namespace") {
      setState({ kind: "idle" });
      went(t[0], key);
      router.push(hrefOf(t[0]));
      return;
    }
    setState({ kind: "many", targets: t });
    requestAnimationFrame(() => menu.current?.querySelector<HTMLElement>("a")?.focus());
  };
  return (
    <span className={s.box} ref={box}>
      <button
        type="button"
        className={s.go}
        onClick={go}
        // Busy, it says so but keeps focus (a disabled button would drop it to the page), and a press does nothing.
        aria-disabled={state.kind === "busy" || undefined}
        aria-expanded={state.kind === "many" ? true : undefined}
      >
        Go to definition
        <span className={s.name}>{at.name.split(".").pop()}</span>
      </button>
      <span className={s.said} role="status">
        {state.kind === "none" && "Not declared in this repository"}
        {state.kind === "local" && "A name bound where it is written"}
        {state.kind === "down" && "Couldn't ask the index just now"}
      </span>
      {state.kind === "many" && (
        <span className={s.menu} ref={menu} role="group" aria-label={`Declarations ${at.name} may mean`}>
          {state.targets!.slice(0, 8).map((t) => (
            <IntentLink key={`${t.path}:${t.head}`} href={hrefOf(t)} className={s.item} onClick={(e) => went(t, byKeyboard(e.nativeEvent))}>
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
