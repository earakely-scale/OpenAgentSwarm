"use client";

import { useMemo, useState } from "react";
import { browserOnly } from "./browserOnly";
import { PlayMark } from "@/components/a11y/PlayMark";
import type { HistoryTimeline, Step } from "@/lib/history";
import s from "./CodeGrowth.module.css";

const CodeGrowth = browserOnly(() => import("./CodeGrowth").then((m) => m.CodeGrowth));
/** The history's reading of a timeline, which the player needs and the page doesn't until the button is pressed. */
const history = () => import("@/lib/history");

type Props = {
  swarm: string;
  repo: string;
  /** The swarm's own page, which file links build on. */
  base: string;
  head: string;
  members: { id: string; harness?: string }[];
  titles: Record<string, string>;
};

/**
 * The code page's offer to watch its repository grow: on a press it reads the swarm's timeline for the repository's
 * accepted changes and plays the map from the first of them to now. The button stays, focusable, until the player is up
 * and has the focus, so the keyboard's place carries over to the player's own button.
 */
export function WatchItGrow({ swarm, repo, base, head, members, titles }: Props) {
  const [state, setState] = useState<"idle" | "loading" | "old" | "error">("idle");
  const [steps, setSteps] = useState<Step[]>();
  const [shown, setShown] = useState(false);
  const names = useMemo(() => new Map(Object.entries(titles)), [titles]);

  const start = async () => {
    if (state === "loading") return;
    setState("loading");
    try {
      const res = await fetch(`/v1/swarms/${encodeURIComponent(swarm)}/timeline`);
      if (!res.ok) throw new Error(String(res.status));
      const [tl, { repoSteps }] = await Promise.all([res.json() as Promise<HistoryTimeline>, history()]);
      for (const t of tl.tasks) if (!names.has(t.id)) names.set(t.id, t.title);
      const got = repoSteps(tl, repo);
      if (!got) return setState("old");
      setSteps(got);
    } catch {
      setState("error");
    }
  };

  return (
    <>
      {steps && <CodeGrowth swarm={swarm} repo={repo} base={base} steps={steps} head={head} members={members} titles={names} standalone onShown={() => setShown(true)} />}
      {!shown && (
        <div className={`card ${s.launch}`}>
          <button type="button" className="btn btn-sm btn-primary" onClick={start} onPointerEnter={() => void history()} onFocus={() => void history()} aria-disabled={state === "loading" || undefined} aria-busy={state === "loading" || undefined}>
            {state === "loading" ? "Reading its history…" : <PlayMark>Watch it grow</PlayMark>}
          </button>
          <span className="faint">
            {state === "old"
              ? "Watching the code grow needs a newer index than the one serving this page."
              : state === "error"
                ? "The history isn't available right now; try again in a moment."
                : `The map of ${repo} from its first accepted change to now, each file appearing as the change that made it lands.`}
          </span>
        </div>
      )}
    </>
  );
}
