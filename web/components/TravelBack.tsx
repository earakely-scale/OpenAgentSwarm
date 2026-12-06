import { IntentLink } from "./IntentLink";
import s from "./TravelBack.module.css";

/** The overview's ways into the swarm's past, under the orbit they continue: its History, and today's story. */
export function TravelBack({ base, today }: { base: string; today: string }) {
  return (
    <div className={s.row}>
      <IntentLink href={`${base}/history`} className={s.link}>
        <svg viewBox="0 0 20 20" width="18" height="18" aria-hidden="true" className={s.icon}>
          <path d="M4.5 10a5.5 5.5 0 1 0 1.7-4" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" />
          <path d="M5.6 2.8 5.9 6.3 9.3 5.8" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" />
          <path d="M10 7v3.3l2.2 1.4" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" />
        </svg>
        <span>
          <b>Travel back</b> through its history: its board, agents, talk and code as they were at any moment, from its
          first step to now
        </span>
        <span aria-hidden="true" className={s.arrow}>
          →
        </span>
      </IntentLink>
      <IntentLink href={`${base}/days/${today}`} className={s.link}>
        <svg viewBox="0 0 20 20" width="18" height="18" aria-hidden="true" className={s.icon}>
          <rect x="3" y="4" width="14" height="13" rx="2.5" fill="none" stroke="currentColor" strokeWidth="1.7" />
          <path d="M3 8h14M7 2.5v3M13 2.5v3" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" />
        </svg>
        <span>
          <b>Today</b> in the swarm, told from its log, and every day before it
        </span>
        <span aria-hidden="true" className={s.arrow}>
          →
        </span>
      </IntentLink>
    </div>
  );
}
