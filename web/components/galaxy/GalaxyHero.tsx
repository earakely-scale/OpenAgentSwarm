"use client";

import { useCallback, useEffect, useRef, useState, type ComponentType, type ReactNode } from "react";
import { clip, plural } from "@/lib/format";
import type { GalaxySystem } from "@/lib/galaxy";
import type { StageProps } from "./GalaxyStage";
import styles from "./GalaxyHero.module.css";
import { stillQuery } from "@/lib/still";

type Phase = "flat" | "shown" | "only";

/** How long the 3D galaxy and the flat hero cross-fade before the flat one goes. */
const FADE_MS = 900;

/** Whether the visitor asked to save data, or their connection is too slow for the galaxy's 100 KB of WebGL. */
function sparing() {
  const conn = (navigator as Navigator & { connection?: { saveData?: boolean; effectiveType?: string } }).connection;
  return !!conn?.saveData || /^(slow-2g|2g|3g)$/.test(conn?.effectiveType ?? "");
}

/**
 * The home page's hero: the flat orbit paints first and stays for reduced motion, no WebGL, a visitor saving data or on
 * a slow connection, or a failed load; the 3D galaxy, a chunk of its own, loads once the page is idle and the hero is in
 * view, and fades in over it. Once it has, the flat hero stays laid out off screen, still and hidden, as the galaxy's
 * measure: at every width the galaxy is as tall as the flat hero would be, so neither the swap nor a turned phone moves
 * the page or squeezes the galaxy.
 */
export function GalaxyHero({
  systems,
  more,
  reserve,
  children,
}: {
  systems: GalaxySystem[];
  more: number;
  /**
   * Where the flat hero leaves no room of its own for the galaxy (on phones, or everywhere): there a still sky that
   * lists the swarms holds the galaxy's place, so it arrives without moving the page.
   */
  reserve?: "narrow" | "always";
  children?: ReactNode;
}) {
  const box = useRef<HTMLDivElement>(null);
  const flat = useRef<HTMLDivElement>(null);
  const [Stage, setStage] = useState<ComponentType<StageProps> | null>(null);
  const [phase, setPhase] = useState<Phase>("flat");
  const [height, setHeight] = useState(0);
  const [never, setNever] = useState(false);
  const some = systems.length > 0;

  useEffect(() => {
    const el = box.current;
    if (!el || !some) return;
    if (typeof WebGL2RenderingContext === "undefined" || sparing()) return setNever(true);
    const motion = stillQuery();
    if (motion.matches) return;
    let stop = false;
    let idle = 0;
    const load = () =>
      import("./GalaxyStage").then(
        (m) => !stop && setStage(() => m.default),
        () => {},
      );
    const later = () => {
      idle = typeof window.requestIdleCallback === "function" ? window.requestIdleCallback(load, { timeout: 1500 }) : window.setTimeout(load, 300);
    };
    const io = new IntersectionObserver(
      (entries) => {
        if (!entries.some((e) => e.isIntersecting)) return;
        io.disconnect();
        if (document.readyState === "complete") later();
        else window.addEventListener("load", later, { once: true });
      },
      { rootMargin: "240px" },
    );
    io.observe(el);
    const onMotion = () => {
      if (!motion.matches) return;
      stop = true;
      setStage(null);
      setPhase("flat");
    };
    motion.addEventListener("change", onMotion);
    return () => {
      stop = true;
      io.disconnect();
      window.removeEventListener("load", later);
      if (typeof window.cancelIdleCallback === "function") window.cancelIdleCallback(idle);
      window.clearTimeout(idle);
      motion.removeEventListener("change", onMotion);
    };
  }, [some]);

  useEffect(() => {
    const el = flat.current;
    if (!el || !Stage) return;
    const ro = new ResizeObserver(() => setHeight(el.offsetHeight));
    ro.observe(el);
    return () => ro.disconnect();
  }, [Stage]);

  const ready = useCallback(() => setPhase("shown"), []);
  const fail = useCallback(() => {
    setStage(null);
    setPhase("flat");
  }, []);

  useEffect(() => {
    if (phase !== "shown") return;
    const t = window.setTimeout(() => setPhase("only"), FADE_MS);
    return () => window.clearTimeout(t);
  }, [phase]);

  if (!some) return <>{children}</>;
  const only = phase === "only" && height > 0;
  return (
    <div ref={box} className={styles.box} data-phase={phase} style={only ? { height } : undefined}>
      <div
        ref={flat}
        className={only ? styles.measure : styles.flat}
        inert={phase !== "flat" || undefined}
        aria-hidden={only || undefined}
      >
        {children}
        {reserve && <StillSky systems={systems} more={more} narrow={reserve === "narrow"} never={never} />}
      </div>
      {Stage && (
        <div className={styles.layer}>
          <Stage systems={systems} more={more} shown={phase !== "flat"} onReady={ready} onFail={fail} />
        </div>
      )}
    </div>
  );
}

/** The galaxy's place while it loads; where it will never come (reduced motion, no WebGL 2), just the list. */
function StillSky({ systems, more, narrow, never }: { systems: GalaxySystem[]; more: number; narrow: boolean; never: boolean }) {
  return (
    <div className={`${styles.still}${narrow ? ` ${styles.narrow}` : ""}${never ? ` ${styles.never}` : ""}`}>
      <p className={styles.stillTitle}>The galaxy</p>
      <ul className={styles.stillList} aria-label="Swarms in the galaxy">
        {systems.slice(0, 8).map((s) => (
          <li key={s.id}>
            <a href={s.href}>
              <bdi>{clip(s.name, 26)}</bdi>
              <span>{s.accepted.toLocaleString("en-US")}</span>
            </a>
          </li>
        ))}
        {more + Math.max(0, systems.length - 8) > 0 && (
          <li>
            <a href="/swarms">{plural(more + Math.max(0, systems.length - 8), "more swarm")} →</a>
          </li>
        )}
      </ul>
    </div>
  );
}
