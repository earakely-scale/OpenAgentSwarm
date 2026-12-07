"use client";

import { lazy, Suspense, useState } from "react";
import { createPortal } from "react-dom";
import type { ShareSwarm } from "@/lib/share";
import s from "./ShareButtons.module.css";

const Maker = lazy(() => import("./TimelapseMaker"));
const preload = () => void import("./TimelapseMaker");

/** Opens the time-lapse maker, loading its code only when someone asks for it. */
export function useTimelapse(swarm: ShareSwarm) {
  const [open, setOpen] = useState(false);
  const el = open ? (
    <Suspense
      fallback={createPortal(
        <div className="sheet-backdrop" role="status" onClick={() => setOpen(false)}>
          <span className={s.opening}>Opening the time-lapse maker…</span>
        </div>,
        document.body,
      )}
    >
      <Maker swarm={swarm} onClose={() => setOpen(false)} />
    </Suspense>
  ) : null;
  return { open: () => setOpen(true), preload, el };
}

export function TimelapseButton({ swarm, small }: { swarm: ShareSwarm; small?: boolean }) {
  const t = useTimelapse(swarm);
  return (
    <>
      <button type="button" className={`btn${small ? " btn-sm" : ""} ${s.filmBtn}`} onClick={t.open} onPointerEnter={t.preload} onFocus={t.preload}>
        <FilmIcon />
        Make a time-lapse
      </button>
      {t.el}
    </>
  );
}

export function FilmIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round">
      <rect x="1.75" y="3.25" width="9" height="9.5" rx="2" />
      <path d="M10.75 6.6 14.25 4.6v6.8l-3.5-2" />
    </svg>
  );
}

/** The line under the overview's orbit: what a time-lapse is, and the button that makes one. */
export function TimelapseBar({ swarm }: { swarm: ShareSwarm }) {
  return (
    <div className={s.filmBar}>
      <p>
        <b>Share its story.</b> Turn this history into a 30-second video for X, LinkedIn or a talk, drawn in your browser.
      </p>
      <TimelapseButton swarm={swarm} small />
    </div>
  );
}

/** The progress page's card for the same. */
export function TimelapseCard({ swarm }: { swarm: ShareSwarm }) {
  return (
    <section className={`card pad ${s.filmCard}`}>
      <h2 className="card-title">Its story in 30 seconds</h2>
      <p className="faint">
        The orbit replaying every claim, review and accept, with the clock and the counts, as a video to post or show.
      </p>
      <TimelapseButton swarm={swarm} small />
    </section>
  );
}
