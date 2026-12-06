"use client";

import { useRouter } from "next/navigation";
import { useEffect, useMemo, useRef, useState } from "react";
import { refresh } from "@/components/AutoRefresh";
import { IntentLink } from "@/components/IntentLink";
import { clip } from "@/lib/format";
import type { LiveEvent } from "@/lib/live";
import { sentBack, timeOf } from "@/lib/liveEvent";
import { Since } from "./Since";
import s from "./HeadMoved.module.css";
import { tell } from "./Tell";
import { useFeed } from "./useFeed";

/** Every event a code view shows: none changes the code it draws but an accept, which it offers rather than draws. */
const ALL = () => true;
const TRIES = 4;

/**
 * The code view's offer of a newer head: when an accept the swarm's feed brings moves the repository on (a task of
 * this repository's, or, where the swarm has one repository, any task's but those the read knows change none), the
 * page says so and offers the new head, which it reads only when the reader asks. The page itself never changes under
 * them. `head` is the commit shown.
 */
export function HeadMoved({
  swarm,
  entries,
  repo,
  head,
  pinned,
  headHref,
  tasks,
  only,
  others,
}: {
  swarm: string;
  entries: number;
  repo: string;
  head: string;
  pinned: boolean;
  /** This path at the repository's head. */
  headHref: string;
  /** The tasks of this repository that weren't accepted at the read: an accept of one lands a change. */
  tasks: string[];
  /** The swarm has this repository alone, so a task the read didn't know lands here too. */
  only: boolean;
  /** Where the swarm has this repository alone, the tasks the read knows that change no repository. */
  others: string[];
}) {
  const router = useRouter();
  const mine = useMemo(() => new Set(tasks), [tasks]);
  const elsewhere = useMemo(() => new Set(others), [others]);
  const lands = (e: LiveEvent) => e.kind === "task.review" && !sentBack(e) && !!e.task && (mine.has(e.task) || (only && !elsewhere.has(e.task)));
  const feed = useFeed(swarm, entries - 1, { shows: ALL, onArrival: (a) => a.live && tell(a.events.filter(lands)) });
  const landed = feed.since.filter(lands);
  const moved = landed.length > 0;
  const shown = useRef(head);
  const [asked, setAsked] = useState(0);
  // A fresh read of the page brings the new head; one a cache kept from before the accept is asked again, a few times.
  // A read past the accept, its head built or not, has nothing more to offer.
  useEffect(() => {
    if (!asked) return;
    if (shown.current !== head || !moved) {
      shown.current = head;
      setAsked(0);
      return;
    }
    if (asked >= TRIES) return;
    // Asked again by itself, it waits for the reader to be still, as every read of a page does (AutoRefresh).
    const t = setTimeout(() => {
      refresh(router);
      setAsked((n) => n + 1);
    }, 2500);
    return () => clearTimeout(t);
  }, [asked, head, router, moved]);
  useEffect(() => {
    shown.current = head;
  }, [head]);
  if (!landed.length) return null;
  const last = landed[landed.length - 1];
  const reading = asked > 0 && asked < TRIES;
  return (
    <div className={s.moved}>
      <span className={s.mark} aria-hidden="true" />
      <p>
        <b>The code moved on.</b>{" "}
        {landed.length === 1 ? (
          <>
            “{clip(last.task_title || last.task, 90)}” was accepted by {clip(last.actor, 30)} <Since iso={timeOf(last)} />
          </>
        ) : (
          <>
            {landed.length} accepted changes since this page was read, the latest <Since iso={timeOf(last)} />
          </>
        )}
        {pinned ? "; this page shows an older commit, which never changes." : head ? `; this page still shows ${repo} at ${head.slice(0, 7)}.` : `; this page shows ${repo} before any change was accepted.`}
      </p>
      {pinned ? (
        <IntentLink href={headHref} className="btn btn-sm">
          See the new head
        </IntentLink>
      ) : (
        <button
          type="button"
          className="btn btn-sm"
          disabled={reading}
          onClick={() => {
            router.refresh();
            setAsked(1);
          }}
        >
          {reading ? "Reading the new head…" : asked >= TRIES ? "Try the new head again" : "See the new head"}
        </button>
      )}
      {asked >= TRIES && <p className="faint">The index hasn&apos;t built the new head yet; it does within a minute or so.</p>}
    </div>
  );
}
