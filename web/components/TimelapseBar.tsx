import type { ShareSwarm } from "@/lib/share";
import s from "./ShareButtons.module.css";
import { TimelapseButton } from "./TimelapseButton";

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
