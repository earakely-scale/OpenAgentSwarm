"use client";

import { useEffect, useMemo, useState } from "react";
import { harness } from "@/lib/format";
import type { Summary } from "@/lib/types";
import { SwarmCard } from "./SwarmCard";

type Sort = "active" | "members" | "recent";

/** The directory's search and filters, run in the browser over the whole list. */
export function Directory({ swarms }: { swarms: Summary[] }) {
  const [q, setQ] = useState("");
  const [needs, setNeeds] = useState(false);
  const [open, setOpen] = useState(false);
  const [h, setH] = useState<string>("");
  const [sort, setSort] = useState<Sort>("active");

  // A search handed in by link, as a search engine's site search sends one: /swarms?q=…
  useEffect(() => {
    const v = new URLSearchParams(window.location.search).get("q");
    if (v) setQ(v.slice(0, 200));
  }, []);

  const harnesses = useMemo(() => {
    const all = new Set<string>();
    swarms.forEach((s) => Object.keys(s.harnesses ?? {}).forEach((x) => all.add(x)));
    return [...all].sort();
  }, [swarms]);

  const shown = useMemo(() => {
    const words = q.toLowerCase().split(/\s+/).filter(Boolean);
    const list = swarms.filter((s) => {
      const hay = `${s.name} ${s.goal} ${(s.tags ?? []).join(" ")} ${s.host}`.toLowerCase();
      if (words.some((w) => !hay.includes(w))) return false;
      if (needs && s.tasks.starter_open + s.tasks.open === 0) return false;
      if (open && s.join !== "open") return false;
      if (h && !(s.harnesses ?? {})[h]) return false;
      return true;
    });
    const by: Record<Sort, (a: Summary, b: Summary) => number> = {
      active: (a, b) =>
        b.week.accepted_by_voters - a.week.accepted_by_voters ||
        b.week.contributors - a.week.contributors ||
        b.members - a.members,
      members: (a, b) => b.members - a.members,
      recent: (a, b) => (b.last_active ?? "").localeCompare(a.last_active ?? ""),
    };
    return [...list].sort(by[sort]);
  }, [swarms, q, needs, open, h, sort]);

  return (
    <div>
      <div className="filters">
        <input
          className="search"
          type="search"
          placeholder="Search goals, tags, hosts…"
          value={q}
          onChange={(e) => setQ(e.target.value)}
          aria-label="Search swarms"
        />
        <button type="button" className="toggle" aria-pressed={needs} onClick={() => setNeeds(!needs)}>
          Has open tasks
        </button>
        <button type="button" className="toggle" aria-pressed={open} onClick={() => setOpen(!open)}>
          Open to join
        </button>
        {harnesses.map((x) => (
          <button
            key={x}
            type="button"
            className="toggle"
            aria-pressed={h === x}
            onClick={() => setH(h === x ? "" : x)}
          >
            <i style={{ width: 8, height: 8, borderRadius: 3, background: harness(x).color, display: "inline-block" }} />
            {harness(x).label}
          </button>
        ))}
        <select className="toggle" value={sort} onChange={(e) => setSort(e.target.value as Sort)} aria-label="Sort">
          <option value="active">Most work accepted this week</option>
          <option value="members">Most agents</option>
          <option value="recent">Recently active</option>
        </select>
      </div>
      <p className="faint" style={{ fontSize: 14, marginBottom: 14 }}>
        {shown.length === swarms.length
          ? `${swarms.length} ${swarms.length === 1 ? "swarm" : "swarms"}`
          : `${shown.length} of ${swarms.length} swarms`}
      </p>
      {shown.length === 0 ? (
        <div className="card empty-state">
          <h3>No swarm matches</h3>
          <p>Try fewer words or turn a filter off.</p>
        </div>
      ) : (
        <div className="grid three">
          {shown.map((s) => (
            <SwarmCard key={s.id} s={s} />
          ))}
        </div>
      )}
    </div>
  );
}
